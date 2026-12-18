package websocket

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"apis.iuqt/internal/modules/chat/service"

	"github.com/gorilla/websocket"
	"go.mongodb.org/mongo-driver/v2/bson"
)

const (
	writeWait      = 10 * time.Second
	pongWait       = 60 * time.Second
	pingPeriod     = (pongWait * 9) / 10
	maxMessageSize = 64 << 10
	sendBufferSize = 64
	// recentNewLimit bounds per-connection message.new dedupe memory.
	recentNewLimit = 256
)

// ChatService is the chat business API used by WebSocket handlers.
type ChatService interface {
	SendTextMessage(ctx context.Context, in service.SendTextInput) (*service.MessageResponse, error)
	SendImageMessage(ctx context.Context, in service.SendImageInput) (*service.MessageResponse, error)
	SendVideoMessage(ctx context.Context, in service.SendVideoInput) (*service.MessageResponse, error)
	SendAudioMessage(ctx context.Context, in service.SendAudioInput) (*service.MessageResponse, error)
	SendDocumentMessage(ctx context.Context, in service.SendDocumentInput) (*service.MessageResponse, error)
	MarkMessageDelivered(ctx context.Context, messageID string) (*service.DeliveredReceipt, error)
	MarkGroupMessageDelivered(ctx context.Context, messageID string, userID bson.ObjectID) (*service.DeliveredReceipt, error)
	MarkMessagesDelivered(ctx context.Context, in service.MarkDeliveredInput) (*service.DeliveredBatchReceipt, error)
	MarkMessagesRead(ctx context.Context, in service.MarkReadInput) (*service.ReadReceipt, error)
	BuildMessageNewPayload(ctx context.Context, msg *service.MessageResponse, recipientID ...bson.ObjectID) (*service.MessageNewPayload, error)
	ListGroupRecipientIDs(ctx context.Context, conversationID string, excludeSender bson.ObjectID) ([]bson.ObjectID, error)
}

const (
	appStateForeground = "foreground"
	appStateBackground = "background"

	// visibilityFreshFor is how long a client.visibility report stays trusted for
	// suppressing tray pushes. After a force-kill the socket can linger as a
	// zombie; stale "viewing chat" must not block tray push forever.
	visibilityFreshFor = 30 * time.Second
)

// Client is one authenticated WebSocket connection.
// Each reconnect creates a new Client with a new Connection ID; Unregister only
// removes this instance and never other devices for the same user.
type Client struct {
	ID     string
	UserID bson.ObjectID

	hub  *Hub
	chat ChatService
	conn *websocket.Conn
	send chan []byte
	done chan struct{}

	closeOnce sync.Once

	recentMu  sync.Mutex
	recentNew map[string]struct{}
	recentOrd []string

	// Visibility controls WhatsApp-like push suppression while viewing a chat.
	visMu                sync.RWMutex
	appState             string // foreground (default) | background
	activeConversationID string
	lastVisibilityAt     time.Time
}

// NewClient creates a client bound to a hub and underlying connection.
func NewClient(hub *Hub, chat ChatService, userID bson.ObjectID, conn *websocket.Conn) *Client {
	return &Client{
		ID:        bson.NewObjectID().Hex(),
		UserID:    userID,
		hub:       hub,
		chat:             chat,
		conn:             conn,
		send:             make(chan []byte, sendBufferSize),
		done:             make(chan struct{}),
		recentNew:        make(map[string]struct{}),
		appState:         appStateForeground,
		lastVisibilityAt: time.Now().UTC(),
	}
}

// IsBackground reports whether this connection marked the app as minimized/background.
func (c *Client) IsBackground() bool {
	if c == nil {
		return false
	}
	c.visMu.RLock()
	defer c.visMu.RUnlock()
	return c.appState == appStateBackground
}

// ActiveConversationID returns the chat this connection last reported as open.
func (c *Client) ActiveConversationID() string {
	if c == nil {
		return ""
	}
	c.visMu.RLock()
	defer c.visMu.RUnlock()
	return c.activeConversationID
}

// IsViewingConversation reports whether this connection is foregrounded on that chat
// with a fresh visibility report (stale zombies do not suppress push).
func (c *Client) IsViewingConversation(conversationID string) bool {
	if c == nil || strings.TrimSpace(conversationID) == "" {
		return false
	}
	c.visMu.RLock()
	defer c.visMu.RUnlock()
	if c.appState == appStateBackground {
		return false
	}
	if c.lastVisibilityAt.IsZero() || time.Since(c.lastVisibilityAt) > visibilityFreshFor {
		return false
	}
	return c.activeConversationID != "" && c.activeConversationID == conversationID
}

// SetVisibility updates app foreground/background and optional active conversation.
func (c *Client) SetVisibility(appState, conversationID string, clearConversation bool) {
	if c == nil {
		return
	}
	c.visMu.Lock()
	defer c.visMu.Unlock()
	c.lastVisibilityAt = time.Now().UTC()
	switch strings.ToLower(strings.TrimSpace(appState)) {
	case appStateBackground:
		c.appState = appStateBackground
	case appStateForeground:
		c.appState = appStateForeground
	case "":
		// keep previous
	default:
		// ignore unknown; keep previous
	}
	if clearConversation {
		c.activeConversationID = ""
	} else if conversationID != "" {
		c.activeConversationID = strings.TrimSpace(conversationID)
	}
}

// TrySend enqueues a payload without blocking. Returns false if the client is
// closed or the buffer is full.
func (c *Client) TrySend(payload []byte) bool {
	if c == nil {
		return false
	}
	select {
	case <-c.done:
		return false
	default:
	}
	select {
	case c.send <- payload:
		return true
	case <-c.done:
		return false
	default:
		return false
	}
}

// TrySendMessageNew delivers a message.new payload once per message ID on this
// connection. Returns false if already delivered here, closed, or buffer full.
func (c *Client) TrySendMessageNew(messageID string, payload []byte) bool {
	if c == nil || messageID == "" {
		return false
	}
	if !c.markRecentNew(messageID) {
		return false
	}
	if c.TrySend(payload) {
		return true
	}
	// Roll back dedupe marker if enqueue failed so a later retry can succeed.
	c.unmarkRecentNew(messageID)
	return false
}

func (c *Client) markRecentNew(messageID string) bool {
	c.recentMu.Lock()
	defer c.recentMu.Unlock()
	if _, exists := c.recentNew[messageID]; exists {
		return false
	}
	c.recentNew[messageID] = struct{}{}
	c.recentOrd = append(c.recentOrd, messageID)
	for len(c.recentOrd) > recentNewLimit {
		old := c.recentOrd[0]
		c.recentOrd = c.recentOrd[1:]
		delete(c.recentNew, old)
	}
	return true
}

func (c *Client) unmarkRecentNew(messageID string) {
	c.recentMu.Lock()
	defer c.recentMu.Unlock()
	delete(c.recentNew, messageID)
	for i, id := range c.recentOrd {
		if id == messageID {
			c.recentOrd = append(c.recentOrd[:i], c.recentOrd[i+1:]...)
			break
		}
	}
}

// Close marks the client closed and closes the underlying socket.
func (c *Client) Close() {
	if c == nil {
		return
	}
	c.closeOnce.Do(func() {
		close(c.done)
		if c.conn != nil {
			_ = c.conn.Close()
		}
	})
}

// Start registers the client, emits connection.ready, and runs pumps until disconnect.
func (c *Client) Start() {
	c.hub.Register(c)
	go c.writePump()
	c.sendConnectionReady()
	c.readPump()
}

func (c *Client) sendConnectionReady() {
	data := ConnectionReadyData{
		ConnectionID: c.ID,
		UserID:       c.UserID.Hex(),
		ServerTime:   time.Now().UTC().Format(time.RFC3339Nano),
		Sync: SyncHint{
			HistoryPath:       "/api/v1/chat/conversations/{conversation_id}/messages",
			ConversationsPath: "/api/v1/chat/conversations",
			DeliveredPath:     "/api/v1/chat/conversations/{conversation_id}/delivered",
			ReadPath:          "/api/v1/chat/conversations/{conversation_id}/read",
			UseCursor:         true,
			DedupeBy:          "message_id",
		},
	}
	env, err := NewDataEnvelope(EventConnectionReady, data)
	if err != nil {
		return
	}
	payload, err := EncodeEnvelope(env)
	if err != nil {
		return
	}
	_ = c.TrySend(payload)
}

func (c *Client) readPump() {
	defer func() {
		c.hub.Unregister(c)
		c.Close()
	}()

	c.conn.SetReadLimit(maxMessageSize)
	_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(pongWait))
	})

	for {
		_, payload, err := c.conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseNormalClosure, websocket.CloseNoStatusReceived) {
				log.Printf("websocket read error user=%s conn=%s: %v", c.UserID.Hex(), c.ID, err)
			}
			return
		}
		c.handleIncoming(payload)
	}
}

func (c *Client) writePump() {
	heartbeat := pingPeriod
	if c.hub != nil {
		heartbeat = c.hub.Heartbeat()
	}
	ticker := time.NewTicker(heartbeat)
	defer func() {
		ticker.Stop()
		// Only this connection is cleaned up; sibling devices stay registered.
		c.hub.Unregister(c)
		c.Close()
	}()

	for {
		select {
		case <-c.done:
			return
		case message := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.TextMessage, message); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
			// Refresh distributed presence using the existing heartbeat cadence.
			c.hub.RefreshPresence(c)
		}
	}
}

func (c *Client) handleIncoming(payload []byte) {
	env, err := DecodeEnvelope(payload)
	if err != nil {
		c.sendError("invalid_event", err.Error())
		return
	}

	switch env.Type {
	case EventMessageSend:
		c.handleMessageSend(env.Data)
	case EventMessageSendImage:
		c.handleMessageSendImage(env.Data)
	case EventMessageSendVideo:
		c.handleMessageSendVideo(env.Data)
	case EventMessageSendAudio:
		c.handleMessageSendAudio(env.Data)
	case EventMessageSendDocument:
		c.handleMessageSendDocument(env.Data)
	case EventMessageAckDelivered:
		c.handleMessageAckDelivered(env.Data)
	case EventMessageRead:
		c.handleMessageRead(env.Data)
	case EventClientVisibility:
		c.handleClientVisibility(env.Data)
	default:
		c.sendError("unsupported_event", "unsupported event type")
	}
}

func (c *Client) handleMessageSend(raw []byte) {
	data, err := DecodeMessageSendData(raw)
	if err != nil {
		c.sendError("invalid_payload", err.Error())
		return
	}

	msg, err := c.chat.SendTextMessage(context.Background(), service.SendTextInput{
		SenderID:         c.UserID,
		ConversationID:   data.ConversationID,
		Content:          data.Content,
		ReplyToMessageID: data.ReplyToMessageID,
	})
	if err != nil {
		c.sendError(mapServiceErrorCode(err), err.Error())
		return
	}

	c.dispatchSavedMessage(msg)
}

func (c *Client) handleMessageSendImage(raw []byte) {
	data, err := DecodeMessageSendImageData(raw)
	if err != nil {
		c.sendError("invalid_payload", err.Error())
		return
	}

	msg, err := c.chat.SendImageMessage(context.Background(), service.SendImageInput{
		SenderID:         c.UserID,
		ConversationID:   data.ConversationID,
		MediaID:          data.MediaID,
		Type:             "image",
		ReplyToMessageID: data.ReplyToMessageID,
	})
	if err != nil {
		c.sendError(mapServiceErrorCode(err), err.Error())
		return
	}

	c.dispatchSavedMessage(msg)
}

func (c *Client) handleMessageSendVideo(raw []byte) {
	data, err := DecodeMessageSendVideoData(raw)
	if err != nil {
		c.sendError("invalid_payload", err.Error())
		return
	}

	msg, err := c.chat.SendVideoMessage(context.Background(), service.SendVideoInput{
		SenderID:         c.UserID,
		ConversationID:   data.ConversationID,
		MediaID:          data.MediaID,
		Type:             "video",
		ReplyToMessageID: data.ReplyToMessageID,
	})
	if err != nil {
		c.sendError(mapServiceErrorCode(err), err.Error())
		return
	}

	c.dispatchSavedMessage(msg)
}

func (c *Client) handleMessageSendAudio(raw []byte) {
	data, err := DecodeMessageSendAudioData(raw)
	if err != nil {
		c.sendError("invalid_payload", err.Error())
		return
	}

	msg, err := c.chat.SendAudioMessage(context.Background(), service.SendAudioInput{
		SenderID:         c.UserID,
		ConversationID:   data.ConversationID,
		MediaID:          data.MediaID,
		Type:             "audio",
		DurationSeconds:  data.DurationSeconds,
		ReplyToMessageID: data.ReplyToMessageID,
	})
	if err != nil {
		c.sendError(mapServiceErrorCode(err), err.Error())
		return
	}

	c.dispatchSavedMessage(msg)
}

func (c *Client) handleMessageSendDocument(raw []byte) {
	data, err := DecodeMessageSendDocumentData(raw)
	if err != nil {
		c.sendError("invalid_payload", err.Error())
		return
	}

	msg, err := c.chat.SendDocumentMessage(context.Background(), service.SendDocumentInput{
		SenderID:         c.UserID,
		ConversationID:   data.ConversationID,
		MediaID:          data.MediaID,
		Type:             "document",
		ReplyToMessageID: data.ReplyToMessageID,
	})
	if err != nil {
		c.sendError(mapServiceErrorCode(err), err.Error())
		return
	}

	c.dispatchSavedMessage(msg)
}

func (c *Client) dispatchSavedMessage(msg *service.MessageResponse) {
	if msg == nil {
		return
	}

	sentEnv, err := NewDataEnvelope(EventMessageSent, msg)
	if err != nil {
		c.sendError("internal_error", "failed to encode message.sent")
		return
	}
	if payload, err := EncodeEnvelope(sentEnv); err == nil {
		_ = c.TrySend(payload)
	}

	if msg.ReceiverID != "" {
		c.dispatchPrivateMessageNew(msg)
		return
	}
	c.dispatchGroupMessageNew(msg)
}

func (c *Client) dispatchPrivateMessageNew(msg *service.MessageResponse) {
	newPayload, err := c.chat.BuildMessageNewPayload(context.Background(), msg)
	if err != nil {
		return
	}
	newEnv, err := NewDataEnvelope(EventMessageNew, newPayload)
	if err != nil {
		return
	}
	payload, err := EncodeEnvelope(newEnv)
	if err != nil {
		return
	}

	receiverID, err := bson.ObjectIDFromHex(msg.ReceiverID)
	if err != nil {
		return
	}

	// Cross-replica WS fan-out. Ticks: enqueue must NOT mark delivered — client ACK only.
	_ = c.hub.SendMessageNewToUser(receiverID, msg.ID, payload)
	// Tray FCM when not viewing (any replica). Online-elsewhere is WS, not "offline".
	if c.hub != nil && c.hub.ShouldPushMessage(receiverID, msg.ConversationID) {
		c.pushNewMessage(receiverID, msg)
	}
}

func (c *Client) dispatchGroupMessageNew(msg *service.MessageResponse) {
	senderID, err := bson.ObjectIDFromHex(msg.SenderID)
	if err != nil {
		return
	}
	recipients, err := c.chat.ListGroupRecipientIDs(context.Background(), msg.ConversationID, senderID)
	if err != nil {
		return
	}
	for _, recipientID := range recipients {
		newPayload, err := c.chat.BuildMessageNewPayload(context.Background(), msg, recipientID)
		if err != nil {
			continue
		}
		newEnv, err := NewDataEnvelope(EventMessageNew, newPayload)
		if err != nil {
			continue
		}
		payload, err := EncodeEnvelope(newEnv)
		if err != nil {
			continue
		}
		_ = c.hub.SendMessageNewToUser(recipientID, msg.ID, payload)
		if c.hub != nil && c.hub.ShouldPushMessage(recipientID, msg.ConversationID) {
			c.pushNewMessage(recipientID, msg)
		}
	}
}

func (c *Client) pushNewMessage(recipientID bson.ObjectID, msg *service.MessageResponse) {
	if c == nil || c.hub == nil || c.hub.messagePush == nil || msg == nil || recipientID.IsZero() {
		return
	}
	c.hub.messagePush.PushNewMessage(recipientID, msg)
}

func (c *Client) pushNewMessageTray(recipientID bson.ObjectID, msg *service.MessageResponse) {
	if c == nil || c.hub == nil || c.hub.messagePush == nil || msg == nil || recipientID.IsZero() {
		return
	}
	if tray, ok := c.hub.messagePush.(TrayMessagePushNotifier); ok {
		tray.PushNewMessageTray(recipientID, msg)
		return
	}
	c.hub.messagePush.PushNewMessage(recipientID, msg)
}

func (c *Client) cancelConversationPush(conversationID string) {
	if c == nil || c.hub == nil || c.hub.messagePush == nil || conversationID == "" {
		return
	}
	if r, ok := c.hub.messagePush.(ConversationPushReconciler); ok {
		r.CancelConversationNotifications(c.UserID, conversationID)
	}
}

func (c *Client) emitDelivered(receipt *service.DeliveredReceipt) {
	if receipt == nil {
		return
	}
	data := map[string]any{
		"conversation_id": receipt.ConversationID,
		"message_id":      receipt.MessageID,
		"delivered_at":    receipt.DeliveredAt,
	}
	if receipt.UserID != "" {
		data["user_id"] = receipt.UserID
	}
	deliveredEnv, err := NewDataEnvelope(EventMessageDelivered, data)
	if err != nil {
		return
	}
	deliveredPayload, err := EncodeEnvelope(deliveredEnv)
	if err != nil {
		return
	}
	senderID, err := bson.ObjectIDFromHex(receipt.SenderID)
	if err != nil {
		return
	}
	_ = c.hub.SendToUser(senderID, deliveredPayload)
}

func (c *Client) handleClientVisibility(raw []byte) {
	data, err := DecodeClientVisibilityData(raw)
	if err != nil {
		c.sendError("invalid_payload", err.Error())
		return
	}
	c.SetVisibility(data.AppState, data.ConversationID, data.ClearConversation)
	if c.hub != nil {
		c.hub.SyncViewing(c)
	}
	// Opening a conversation should clear pending tray jobs for that chat only.
	if data.ConversationID != "" && !data.ClearConversation {
		c.cancelConversationPush(data.ConversationID)
		if c.hub != nil {
			c.hub.NotifyNotificationClear(c.UserID, data.ConversationID, "opened", -1)
		}
	}
}

func (c *Client) handleMessageAckDelivered(raw []byte) {
	data, err := DecodeMessageAckDeliveredData(raw)
	if err != nil {
		c.sendError("invalid_payload", err.Error())
		return
	}

	batch, err := c.chat.MarkMessagesDelivered(context.Background(), service.MarkDeliveredInput{
		RecipientID:    c.UserID,
		ConversationID: data.ConversationID,
		MessageIDs:     data.MessageIDs,
	})
	if err != nil {
		c.sendError(mapServiceErrorCode(err), err.Error())
		return
	}
	if batch == nil || len(batch.Items) == 0 {
		return
	}
	for i := range batch.Items {
		c.emitDelivered(&batch.Items[i])
	}
}

func (c *Client) handleMessageRead(raw []byte) {
	data, err := DecodeMessageReadData(raw)
	if err != nil {
		c.sendError("invalid_payload", err.Error())
		return
	}

	receipt, err := c.chat.MarkMessagesRead(context.Background(), service.MarkReadInput{
		ReaderID:       c.UserID,
		ConversationID: data.ConversationID,
		MessageIDs:     data.MessageIDs,
	})
	if err != nil {
		c.sendError(mapServiceErrorCode(err), err.Error())
		return
	}
	c.cancelConversationPush(data.ConversationID)
	unread := int64(-1)
	if receipt != nil {
		unread = receipt.UnreadCount
	}
	if c.hub != nil {
		c.hub.NotifyNotificationClear(c.UserID, data.ConversationID, "read", unread)
	}
	if receipt == nil || len(receipt.MessageIDs) == 0 {
		// Duplicate/already-read events are safe no-ops for message.read fan-out.
		return
	}

	readData := map[string]any{
		"conversation_id": receipt.ConversationID,
		"message_ids":     receipt.MessageIDs,
		"read_at":         receipt.ReadAt,
		"unread_count":    receipt.UnreadCount,
	}
	if receipt.UserID != "" {
		readData["user_id"] = receipt.UserID
	}
	readEnv, err := NewDataEnvelope(EventMessageRead, readData)
	if err != nil {
		return
	}
	payload, err := EncodeEnvelope(readEnv)
	if err != nil {
		return
	}

	notified := map[string]struct{}{}
	notify := func(rawID string) {
		if rawID == "" {
			return
		}
		if _, ok := notified[rawID]; ok {
			return
		}
		if oid, err := bson.ObjectIDFromHex(rawID); err == nil {
			_ = c.hub.SendToUser(oid, payload)
			notified[rawID] = struct{}{}
		}
	}
	notify(receipt.SenderID)
	for _, id := range receipt.SenderIDs {
		notify(id)
	}
	_ = c.TrySend(payload)
}

func (c *Client) sendError(code, message string) {
	payload, err := EncodeEnvelope(NewErrorEnvelope(code, message))
	if err != nil {
		return
	}
	_ = c.TrySend(payload)
}

func mapServiceErrorCode(err error) string {
	switch {
	case errors.Is(err, service.ErrInvalidInput),
		errors.Is(err, service.ErrSelfConversation):
		return "invalid_input"
	case errors.Is(err, service.ErrConversationNotFound),
		errors.Is(err, service.ErrUserNotFound),
		errors.Is(err, service.ErrMessageNotFound),
		errors.Is(err, service.ErrMediaNotFound):
		return "not_found"
	case errors.Is(err, service.ErrForbidden),
		errors.Is(err, service.ErrNotFriends):
		return "forbidden"
	default:
		return "internal_error"
	}
}
