package websocket

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"apis.iuqt/internal/modules/chat/service"
	"apis.iuqt/internal/presence"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// PresenceObserver is notified when a user transitions online or fully offline.
type PresenceObserver interface {
	UserCameOnline(userID bson.ObjectID)
	UserWentOffline(userID bson.ObjectID, lastSeenAt time.Time)
}

// MessagePushNotifier enqueues tray/background push when ShouldPushMessage is true
// (recipient not viewing the conversation on any replica). Cross-replica WS is separate.
type MessagePushNotifier interface {
	PushNewMessage(recipientID bson.ObjectID, msg *service.MessageResponse)
}

// TrayMessagePushNotifier pushes a tray notification while the user already got
// message.new over WebSocket (minimized / other screen / inbox). Grey ticks still
// come only from client delivery ACK — not from WS enqueue.
type TrayMessagePushNotifier interface {
	MessagePushNotifier
	PushNewMessageTray(recipientID bson.ObjectID, msg *service.MessageResponse)
}

// ConversationPushReconciler cancels pending aggregated chat pushes when the user
// opens or reads a conversation (HTTP or WebSocket).
type ConversationPushReconciler interface {
	CancelConversationNotifications(userID bson.ObjectID, conversationID string)
}

// Hub tracks local in-memory WebSocket connections by authenticated user ID.
// Cross-replica delivery uses Redis Pub/Sub (realtime.Fanout) when configured.
// Redis presence tracks online/viewing for FCM gating across instances.
type Hub struct {
	mu      sync.RWMutex
	clients map[string]map[*Client]struct{}

	presence    presence.Tracker
	viewing     presence.ViewingTracker
	instanceID  string
	heartbeat   time.Duration
	presenceTo  time.Duration
	observer    PresenceObserver
	messagePush MessagePushNotifier
	fanout      FanoutPublisher
}

// FanoutPublisher delivers a WebSocket payload to the user's devices across API replicas.
type FanoutPublisher interface {
	Publish(ctx context.Context, userID bson.ObjectID, payload []byte)
	PublishEx(ctx context.Context, userID bson.ObjectID, payload []byte, messageID string) int
}

// HubOptions configures distributed presence integration.
type HubOptions struct {
	Presence   presence.Tracker
	Viewing    presence.ViewingTracker
	InstanceID string
	Heartbeat  time.Duration
}

// NewHub creates an empty local connection hub without Redis presence.
func NewHub() *Hub {
	return &Hub{
		clients:   make(map[string]map[*Client]struct{}),
		presence:  presence.Noop{},
		viewing:   presence.NoopViewing{},
		heartbeat: pingPeriod,
	}
}

// NewHubWithPresence creates a hub that mirrors connection lifecycle into Redis.
func NewHubWithPresence(opts HubOptions) *Hub {
	h := NewHub()
	if opts.Presence != nil {
		h.presence = opts.Presence
	}
	if opts.Viewing != nil {
		h.viewing = opts.Viewing
	} else if vt, ok := opts.Presence.(presence.ViewingTracker); ok {
		h.viewing = vt
	}
	h.instanceID = opts.InstanceID
	if opts.Heartbeat > 0 {
		h.heartbeat = opts.Heartbeat
	}
	h.presenceTo = 2 * time.Second
	return h
}

// SetFanout attaches cross-replica WebSocket delivery for all user-targeted events.
func (h *Hub) SetFanout(fanout FanoutPublisher) {
	if h == nil {
		return
	}
	h.fanout = fanout
}

// DeliverLocal implements realtime.LocalDeliverer: local sockets only (no Redis publish).
// Used by the fan-out subscriber and by PublishEx on the originating instance.
// messageID enables message.new dedupe; session_replaced closes local sockets after send.
func (h *Hub) DeliverLocal(userID bson.ObjectID, payload []byte, messageID string) int {
	if h == nil || userID.IsZero() || len(payload) == 0 {
		return 0
	}
	var delivered int
	if strings.TrimSpace(messageID) != "" {
		delivered = h.sendMessageNewLocal(userID, messageID, payload)
	} else {
		delivered = h.sendToUserLocal(userID, payload)
	}
	if isSessionReplacedPayload(payload) {
		h.closeUserLocal(userID)
	}
	return delivered
}

// SetPresenceObserver registers callbacks for online/offline transitions.
func (h *Hub) SetPresenceObserver(observer PresenceObserver) {
	if h == nil {
		return
	}
	h.observer = observer
}

// SetMessagePush registers offline message push delivery. Nil disables it.
func (h *Hub) SetMessagePush(notifier MessagePushNotifier) {
	if h == nil {
		return
	}
	h.messagePush = notifier
}

// Heartbeat returns the local ping / presence refresh interval.
func (h *Hub) Heartbeat() time.Duration {
	if h == nil || h.heartbeat <= 0 {
		return pingPeriod
	}
	return h.heartbeat
}

// InstanceID returns this server's presence instance id.
func (h *Hub) InstanceID() string {
	if h == nil {
		return ""
	}
	return h.instanceID
}

// Register adds a connection for the client's authenticated user.
func (h *Hub) Register(client *Client) {
	if h == nil || client == nil {
		return
	}
	key := client.UserID.Hex()
	wasOffline := !h.userOnline(client.UserID)

	h.mu.Lock()
	if h.clients[key] == nil {
		h.clients[key] = make(map[*Client]struct{})
	}
	h.clients[key][client] = struct{}{}
	h.mu.Unlock()

	h.registerPresence(client)

	if wasOffline && h.observer != nil {
		h.observer.UserCameOnline(client.UserID)
	}
}

// Unregister removes a connection and cleans up empty user entries.
func (h *Hub) Unregister(client *Client) {
	if h == nil || client == nil {
		return
	}
	key := client.UserID.Hex()
	h.mu.Lock()
	conns, ok := h.clients[key]
	if !ok {
		h.mu.Unlock()
		return
	}
	if _, exists := conns[client]; !exists {
		h.mu.Unlock()
		return
	}
	delete(conns, client)
	if len(conns) == 0 {
		delete(h.clients, key)
	}
	h.mu.Unlock()

	h.removePresence(client)

	if h.observer != nil && !h.userOnline(client.UserID) {
		h.observer.UserWentOffline(client.UserID, time.Now().UTC())
	}
}

// userOnline reports distributed or local online state for transition detection.
func (h *Hub) userOnline(userID bson.ObjectID) bool {
	if h == nil {
		return false
	}
	if h.presence != nil {
		ctx, cancel := context.WithTimeout(context.Background(), h.presenceTimeout())
		defer cancel()
		online, err := h.presence.IsOnline(ctx, userID.Hex())
		if err == nil && online {
			return true
		}
	}
	return h.HasConnection(userID)
}

// RefreshPresence renews Redis TTL for one local connection and its viewing state.
func (h *Hub) RefreshPresence(client *Client) {
	if h == nil || client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), h.presenceTimeout())
	defer cancel()
	if h.presence != nil {
		if err := h.presence.RefreshConnection(ctx, client.UserID.Hex(), client.ID); err != nil {
			log.Printf("presence refresh user=%s conn=%s: %v", client.UserID.Hex(), client.ID, err)
		}
	}
	if h.viewing != nil {
		if err := h.viewing.RefreshViewing(ctx, client.UserID.Hex(), client.ID); err != nil {
			log.Printf("viewing refresh user=%s conn=%s: %v", client.UserID.Hex(), client.ID, err)
		}
	}
}

// SyncViewing mirrors client.visibility into Redis so other API replicas can suppress push.
func (h *Hub) SyncViewing(client *Client) {
	if h == nil || client == nil || h.viewing == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), h.presenceTimeout())
	defer cancel()
	client.visMu.RLock()
	appState := client.appState
	convID := client.activeConversationID
	fresh := !client.lastVisibilityAt.IsZero() && time.Since(client.lastVisibilityAt) <= visibilityFreshFor
	client.visMu.RUnlock()
	viewing := fresh && appState != appStateBackground && strings.TrimSpace(convID) != ""
	if !viewing {
		if err := h.viewing.ClearViewing(ctx, client.UserID.Hex(), client.ID); err != nil {
			log.Printf("viewing clear user=%s conn=%s: %v", client.UserID.Hex(), client.ID, err)
		}
		return
	}
	if err := h.viewing.SetViewing(ctx, client.UserID.Hex(), client.ID, convID); err != nil {
		log.Printf("viewing set user=%s conn=%s conv=%s: %v", client.UserID.Hex(), client.ID, convID, err)
	}
}

func (h *Hub) registerPresence(client *Client) {
	if h.presence == nil || h.instanceID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), h.presenceTimeout())
	defer cancel()
	err := h.presence.RegisterConnection(ctx, presence.Connection{
		UserID:           client.UserID.Hex(),
		ServerInstanceID: h.instanceID,
		ConnectionID:     client.ID,
		LastSeenAt:       time.Now().UTC(),
	})
	if err != nil {
		// Local socket remains valid even if Redis is unavailable.
		log.Printf("presence register user=%s conn=%s: %v", client.UserID.Hex(), client.ID, err)
	}
}

func (h *Hub) removePresence(client *Client) {
	ctx, cancel := context.WithTimeout(context.Background(), h.presenceTimeout())
	defer cancel()
	if h.presence != nil {
		if err := h.presence.RemoveConnection(ctx, client.UserID.Hex(), client.ID); err != nil {
			log.Printf("presence remove user=%s conn=%s: %v", client.UserID.Hex(), client.ID, err)
		}
	}
	if h.viewing != nil {
		if err := h.viewing.ClearViewing(ctx, client.UserID.Hex(), client.ID); err != nil {
			log.Printf("viewing remove user=%s conn=%s: %v", client.UserID.Hex(), client.ID, err)
		}
	}
}

func (h *Hub) presenceTimeout() time.Duration {
	if h.presenceTo > 0 {
		return h.presenceTo
	}
	return 2 * time.Second
}

// sendToUserLocal delivers only to sockets on this process.
func (h *Hub) sendToUserLocal(userID bson.ObjectID, payload []byte) int {
	if h == nil || len(payload) == 0 {
		return 0
	}
	clients := h.snapshot(userID)
	delivered := 0
	for _, client := range clients {
		if client.TrySend(payload) {
			delivered++
		}
	}
	return delivered
}

// SendToUser delivers a payload to the user on this instance and all other API replicas.
// Returns the number of *local* connections that accepted the payload (remote count unknown).
func (h *Hub) SendToUser(userID bson.ObjectID, payload []byte) int {
	if h == nil || userID.IsZero() || len(payload) == 0 {
		return 0
	}
	if h.fanout != nil {
		return h.fanout.PublishEx(context.Background(), userID, payload, "")
	}
	return h.sendToUserLocal(userID, payload)
}

func (h *Hub) closeUserLocal(userID bson.ObjectID) {
	for _, client := range h.snapshot(userID) {
		client.Close()
	}
}

// ReplaceUserSessions notifies then closes connections for the user on every instance.
// Used when a new login replaces older sessions (single-device policy).
func (h *Hub) ReplaceUserSessions(userID bson.ObjectID, payload []byte) int {
	if h == nil {
		return 0
	}
	// Fan-out delivers + closes on each instance via DeliverLocal(session_replaced).
	n := h.SendToUser(userID, payload)
	if h.fanout == nil {
		h.closeUserLocal(userID)
	}
	return n
}

// ShouldPushMessage reports whether a chat message should also be sent via tray push
// after WebSocket fan-out (or when deciding tray vs silent).
//
// WhatsApp-like rules:
//   - any device freshly viewing THIS conversation (local OR Redis) → no push
//   - otherwise (offline, inbox, other chat, background, stale/zombie socket) → push
// Redis errors fall back to local-only (may over-notify; never invents viewing).
func (h *Hub) ShouldPushMessage(userID bson.ObjectID, conversationID string) bool {
	if h == nil {
		return true
	}
	for _, client := range h.snapshot(userID) {
		if client.IsViewingConversation(conversationID) {
			return false
		}
	}
	if h.viewing != nil && conversationID != "" {
		ctx, cancel := context.WithTimeout(context.Background(), h.presenceTimeout())
		defer cancel()
		viewing, err := h.viewing.IsViewingConversation(ctx, userID.Hex(), conversationID)
		if err != nil {
			log.Printf("viewing check user=%s conv=%s: %v", userID.Hex(), conversationID, err)
		} else if viewing {
			return false
		}
	}
	return true
}

// PublishToUser is an alias of SendToUser (cross-replica when fan-out is configured).
func (h *Hub) PublishToUser(userID bson.ObjectID, payload []byte) {
	_ = h.SendToUser(userID, payload)
}

// NotifyNotificationClear tells the user's devices to dismiss tray notifications for one chat.
// The OS cannot be cleared by the server; Flutter must cancel local notifications.
func (h *Hub) NotifyNotificationClear(userID bson.ObjectID, conversationID, reason string, unreadCount int64) {
	if h == nil || userID.IsZero() || conversationID == "" {
		return
	}
	data := map[string]any{
		"conversation_id": conversationID,
		"reason":          reason,
	}
	if unreadCount >= 0 {
		data["unread_count"] = unreadCount
	}
	env, err := NewDataEnvelope(EventNotificationClear, data)
	if err != nil {
		return
	}
	payload, err := EncodeEnvelope(env)
	if err != nil {
		return
	}
	h.PublishToUser(userID, payload)
}

func (h *Hub) sendMessageNewLocal(userID bson.ObjectID, messageID string, payload []byte) int {
	if h == nil || messageID == "" || len(payload) == 0 {
		return 0
	}
	clients := h.snapshot(userID)
	delivered := 0
	for _, client := range clients {
		if client.TrySendMessageNew(messageID, payload) {
			delivered++
		}
	}
	return delivered
}

// SendMessageNewToUser delivers message.new across replicas with per-connection message-id dedupe.
// Returns local accept count only; do not use it alone to decide FCM (use ShouldPushMessage / IsUserOnline).
func (h *Hub) SendMessageNewToUser(userID bson.ObjectID, messageID string, payload []byte) int {
	if h == nil || userID.IsZero() || messageID == "" || len(payload) == 0 {
		return 0
	}
	if h.fanout != nil {
		return h.fanout.PublishEx(context.Background(), userID, payload, messageID)
	}
	return h.sendMessageNewLocal(userID, messageID, payload)
}

// IsUserOnline reports whether the user has any live connection (local or Redis presence).
// Used for observability; FCM tray gating uses ShouldPushMessage (viewing), not online alone.
func (h *Hub) IsUserOnline(userID bson.ObjectID) bool {
	return h.userOnline(userID)
}

func isSessionReplacedPayload(payload []byte) bool {
	env, err := DecodeEnvelope(payload)
	if err != nil || env == nil {
		return false
	}
	return env.Type == EventSessionReplaced
}

func (h *Hub) snapshot(userID bson.ObjectID) []*Client {
	key := userID.Hex()
	h.mu.RLock()
	defer h.mu.RUnlock()
	conns := h.clients[key]
	clients := make([]*Client, 0, len(conns))
	for client := range conns {
		clients = append(clients, client)
	}
	return clients
}

// IsRegistered reports whether a specific connection instance is still in the hub.
func (h *Hub) IsRegistered(client *Client) bool {
	if h == nil || client == nil {
		return false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	conns := h.clients[client.UserID.Hex()]
	_, ok := conns[client]
	return ok
}

// ConnectionCount returns how many local connections a user currently has.
func (h *Hub) ConnectionCount(userID bson.ObjectID) int {
	if h == nil {
		return 0
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients[userID.Hex()])
}

// HasConnection reports whether the user has at least one local connection.
func (h *Hub) HasConnection(userID bson.ObjectID) bool {
	return h.ConnectionCount(userID) > 0
}
