package websocket

import (
	"context"
	"log"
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

// MessagePushNotifier delivers a background push when message.new could not be
// delivered to any local socket (offline / other instance).
type MessagePushNotifier interface {
	PushNewMessage(recipientID bson.ObjectID, msg *service.MessageResponse)
}

// TrayMessagePushNotifier pushes a tray notification while the user already got
// the message over WebSocket (minimized / other screen). Must NOT treat this as
// a new delivery-ack path (ticks already updated via WS).
type TrayMessagePushNotifier interface {
	MessagePushNotifier
	PushNewMessageTray(recipientID bson.ObjectID, msg *service.MessageResponse)
}

// Hub tracks local in-memory WebSocket connections by authenticated user ID.
// Redis presence (optional) records distributed online state for multi-instance
// routing decisions. Redis presence alone cannot push bytes to sockets on
// another process — that requires a future NATS (or similar) fan-out path.
type Hub struct {
	mu      sync.RWMutex
	clients map[string]map[*Client]struct{}

	presence    presence.Tracker
	instanceID  string
	heartbeat   time.Duration
	presenceTo  time.Duration
	observer    PresenceObserver
	messagePush MessagePushNotifier
}

// HubOptions configures distributed presence integration.
type HubOptions struct {
	Presence   presence.Tracker
	InstanceID string
	Heartbeat  time.Duration
}

// NewHub creates an empty local connection hub without Redis presence.
func NewHub() *Hub {
	return &Hub{
		clients:   make(map[string]map[*Client]struct{}),
		presence:  presence.Noop{},
		heartbeat: pingPeriod,
	}
}

// NewHubWithPresence creates a hub that mirrors connection lifecycle into Redis.
func NewHubWithPresence(opts HubOptions) *Hub {
	h := NewHub()
	if opts.Presence != nil {
		h.presence = opts.Presence
	}
	h.instanceID = opts.InstanceID
	if opts.Heartbeat > 0 {
		h.heartbeat = opts.Heartbeat
	}
	h.presenceTo = 2 * time.Second
	return h
}

// SetPresenceObserver registers callbacks for online/offline transitions.
func (h *Hub) SetPresenceObserver(observer PresenceObserver) {
	if h == nil {
		return
	}
	h.observer = observer
}

// SetMessagePush registers offline message push delivery (JPush). Nil disables it.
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

// RefreshPresence renews Redis TTL for one local connection.
func (h *Hub) RefreshPresence(client *Client) {
	if h == nil || client == nil || h.presence == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), h.presenceTimeout())
	defer cancel()
	if err := h.presence.RefreshConnection(ctx, client.UserID.Hex(), client.ID); err != nil {
		log.Printf("presence refresh user=%s conn=%s: %v", client.UserID.Hex(), client.ID, err)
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
	if h.presence == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), h.presenceTimeout())
	defer cancel()
	if err := h.presence.RemoveConnection(ctx, client.UserID.Hex(), client.ID); err != nil {
		log.Printf("presence remove user=%s conn=%s: %v", client.UserID.Hex(), client.ID, err)
	}
}

func (h *Hub) presenceTimeout() time.Duration {
	if h.presenceTo > 0 {
		return h.presenceTo
	}
	return 2 * time.Second
}

// SendToUser delivers a payload to every active local connection for the user.
// Slow or closed connections are skipped; delivery is best-effort for this process.
// Returns the number of connections that accepted the payload.
func (h *Hub) SendToUser(userID bson.ObjectID, payload []byte) int {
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

// ReplaceUserSessions notifies then closes every local connection for the user.
// Used when a new login replaces older sessions (single-device policy).
func (h *Hub) ReplaceUserSessions(userID bson.ObjectID, payload []byte) int {
	if h == nil {
		return 0
	}
	clients := h.snapshot(userID)
	notified := 0
	for _, client := range clients {
		if len(payload) > 0 && client.TrySend(payload) {
			notified++
		}
		client.Close()
	}
	return notified
}

// ShouldPushMessage reports whether a chat message should also be sent via JPush
// after WebSocket delivery already succeeded.
//
// WhatsApp-like rules:
//   - no local sockets → push (caller uses offline path instead; still true)
//   - any device viewing this conversation → no push
//   - any device explicitly backgrounded → push
//   - any device foreground on a *different* reported chat → push
//   - otherwise (foreground, no chat reported) → no push (WS is enough; avoids dupes)
func (h *Hub) ShouldPushMessage(userID bson.ObjectID, conversationID string) bool {
	if h == nil {
		return true
	}
	clients := h.snapshot(userID)
	if len(clients) == 0 {
		return true
	}
	needPush := false
	for _, client := range clients {
		if client.IsViewingConversation(conversationID) {
			return false
		}
		if client.IsBackground() {
			needPush = true
			continue
		}
		// Foreground on another explicitly reported conversation.
		if active := client.ActiveConversationID(); active != "" && active != conversationID {
			needPush = true
		}
	}
	return needPush
}

// SendMessageNewToUser delivers a message.new payload to the user's local
// connections with per-connection message-id dedupe.
func (h *Hub) SendMessageNewToUser(userID bson.ObjectID, messageID string, payload []byte) int {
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
