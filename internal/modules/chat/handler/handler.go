package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"apis.iuqt/internal/middleware"
	"apis.iuqt/internal/modules/auth/token"
	"apis.iuqt/internal/modules/chat/service"
	"apis.iuqt/internal/modules/live/notify"
	appws "apis.iuqt/internal/websocket"
	"apis.iuqt/pkg/utils"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Handler holds HTTP handlers for chat endpoints.
type Handler struct {
	service  *service.Service
	tokens   *token.Manager
	hub      *appws.Hub
	push     notify.PushSender
	delivery *notify.DeliveryTracker
	fallback *notify.PushFallbackScheduler
}

// New creates a chat HTTP handler.
// hub may be nil only in tests that do not exercise WebSocket routes.
func New(svc *service.Service, tokens *token.Manager, hub *appws.Hub) *Handler {
	return &Handler{service: svc, tokens: tokens, hub: hub}
}

// SetPush attaches JPush delivery for offline messages and group membership.
func (h *Handler) SetPush(sender notify.PushSender) {
	if h == nil {
		return
	}
	h.push = sender
	if h.hub != nil {
		h.hub.SetMessagePush(h)
	}
}

// SetDeliveryTracker enables WhatsApp-like double-grey ticks after JPush 送达.
func (h *Handler) SetDeliveryTracker(tracker *notify.DeliveryTracker) {
	if h == nil {
		return
	}
	h.delivery = tracker
}

// SetPushFallback attaches delayed tray push when presence initially suppresses (B3).
func (h *Handler) SetPushFallback(fallback *notify.PushFallbackScheduler) {
	if h == nil {
		return
	}
	h.fallback = fallback
	if h.delivery != nil {
		h.delivery.Fallback = fallback
	}
}

// PushNewMessage implements appws.MessagePushNotifier for offline recipients.
// Tracks JPush msg_id so device 送达 can upgrade ticks without Flutter running.
func (h *Handler) PushNewMessage(recipientID bson.ObjectID, msg *service.MessageResponse) {
	h.pushChatMessage(recipientID, msg, true)
}

// PushNewMessageTray implements TrayMessagePushNotifier when WS already got
// message.new but the user is not viewing that chat (minimized / inbox / other chat).
// Still tracks JPush 送达 so grey ticks advance without opening the app.
func (h *Handler) PushNewMessageTray(recipientID bson.ObjectID, msg *service.MessageResponse) {
	h.pushChatMessage(recipientID, msg, true)
}

func (h *Handler) pushChatMessage(recipientID bson.ObjectID, msg *service.MessageResponse, trackDelivery bool) {
	if h == nil || h.push == nil || msg == nil || recipientID.IsZero() {
		return
	}
	payload := messagePushPayload(msg)
	payload.UserID = recipientID.Hex()
	if msg.ReceiverID == "" && h.service != nil {
		if g, err := h.service.GetGroup(rContextBackground(), recipientID, msg.ConversationID); err == nil && g != nil {
			payload.GroupName = g.Name
		}
	}
	if !trackDelivery || h.delivery == nil {
		notify.Async(h.push, []bson.ObjectID{recipientID}, payload)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var receipt *notify.PushReceipt
		if rs, ok := h.push.(notify.ReceiptPushSender); ok {
			var err error
			receipt, err = rs.SendToUsersWithReceipt(ctx, []bson.ObjectID{recipientID}, payload)
			if err != nil {
				return
			}
		} else {
			_ = h.push.SendToUsers(ctx, []bson.ObjectID{recipientID}, payload)
			return
		}
		mid, err := bson.ObjectIDFromHex(msg.ID)
		if err != nil {
			return
		}
		cid, err := bson.ObjectIDFromHex(msg.ConversationID)
		if err != nil {
			return
		}
		h.delivery.TrackOfflineMessagePush(ctx, recipientID, notify.ConversationMessageRef{
			MessageID: mid, ConversationID: cid, Group: msg.ReceiverID == "",
		}, receipt)
	}()
}

type createConversationBody struct {
	ReceiverID string `json:"receiver_id"`
}

type sendMessageBody struct {
	Content          string `json:"content"`
	ReplyToMessageID string `json:"reply_to_message_id"`
}

type sendMediaMessageBody struct {
	MediaID          string `json:"media_id"`
	Type             string `json:"type"`
	DurationSeconds  *int   `json:"duration_seconds"`
	ReplyToMessageID string `json:"reply_to_message_id"`
}

type markReadBody struct {
	MessageIDs []string `json:"message_ids"`
}

type markDeliveredBody struct {
	MessageIDs []string `json:"message_ids"`
}

type receiptStatusBody struct {
	MessageIDs []string `json:"message_ids"`
}

type deleteMessagesBody struct {
	MessageIDs  []string `json:"message_ids"`
	ForEveryone bool     `json:"for_everyone"`
}

type editMessageBody struct {
	Content string `json:"content"`
}

type pinMessageBody struct {
	Duration string `json:"duration"`
}

type forwardMessagesBody struct {
	SourceConversationID  string   `json:"source_conversation_id"`
	MessageIDs            []string `json:"message_ids"`
	TargetUserIDs         []string `json:"target_user_ids"`
	TargetConversationIDs []string `json:"target_conversation_ids"`
}

type sendContactMessageBody struct {
	ContactUserID string `json:"contact_user_id"`
}

type shareContactBody struct {
	ContactUserID         string   `json:"contact_user_id"`
	TargetUserIDs         []string `json:"target_user_ids"`
	TargetConversationIDs []string `json:"target_conversation_ids"`
}

type createGroupBody struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	ImageMediaID string   `json:"image_media_id"`
	MemberIDs    []string `json:"member_ids"`
}

type updateGroupBody struct {
	Name         *string `json:"name"`
	Description  *string `json:"description"`
	ImageMediaID *string `json:"image_media_id"`
	ClearImage   bool    `json:"clear_image"`
}

type addMembersBody struct {
	MemberIDs []string `json:"member_ids"`
}

type setRoleBody struct {
	Role string `json:"role"`
}

type nicknameBody struct {
	Nickname string `json:"nickname"`
}

// RegisterRoutes mounts authenticated chat routes on the mux.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/chat/conversations", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.ListConversations)))
	mux.Handle("GET /api/v1/chat/conversations/archived", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.ListArchivedConversations)))
	mux.Handle("GET /api/v1/chat/conversations/{conversation_id}/contact", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.GetPrivateContact)))
	mux.Handle("GET /api/v1/chat/conversations/{conversation_id}/media", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.ListConversationMedia)))
	mux.Handle("POST /api/v1/chat/conversations", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.CreateOrGetConversation)))
	mux.Handle("POST /api/v1/chat/conversations/{conversation_id}/archive", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.ArchiveConversation)))
	mux.Handle("DELETE /api/v1/chat/conversations/{conversation_id}/archive", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.UnarchiveConversation)))
	mux.Handle("POST /api/v1/chat/conversations/{conversation_id}/pin", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.PinConversation)))
	mux.Handle("DELETE /api/v1/chat/conversations/{conversation_id}/pin", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.UnpinConversation)))
	mux.Handle("GET /api/v1/chat/conversations/{conversation_id}/messages", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.ListMessages)))
	mux.Handle("GET /api/v1/chat/conversations/{conversation_id}/messages/search", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.SearchMessages)))
	mux.Handle("GET /api/v1/chat/conversations/{conversation_id}/messages/around/{message_id}", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.ListMessagesAround)))
	mux.Handle("POST /api/v1/chat/conversations/{conversation_id}/messages", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.SendMessage)))
	mux.Handle("POST /api/v1/chat/conversations/{conversation_id}/messages/media", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.SendMediaMessage)))
	mux.Handle("POST /api/v1/chat/conversations/{conversation_id}/delivered", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.MarkDelivered)))
	mux.Handle("POST /api/v1/chat/conversations/{conversation_id}/receipt-status", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.LookupReceiptStatus)))
	mux.Handle("POST /api/v1/chat/conversations/{conversation_id}/read", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.MarkRead)))
	mux.Handle("POST /api/v1/chat/conversations/{conversation_id}/messages/delete", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.DeleteMessages)))
	mux.Handle("POST /api/v1/chat/messages/forward", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.ForwardMessages)))
	mux.Handle("POST /api/v1/chat/messages/share-contact", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.ShareContact)))
	mux.Handle("POST /api/v1/chat/conversations/{conversation_id}/messages/contact", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.SendContactMessage)))
	mux.Handle("PATCH /api/v1/chat/conversations/{conversation_id}/messages/{message_id}", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.EditMessage)))
	mux.Handle("POST /api/v1/chat/conversations/{conversation_id}/messages/{message_id}/pin", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.PinMessage)))
	mux.Handle("DELETE /api/v1/chat/conversations/{conversation_id}/messages/{message_id}/pin", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.UnpinMessage)))
	mux.Handle("GET /api/v1/chat/conversations/{conversation_id}/pins", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.ListPins)))
	mux.Handle("POST /api/v1/chat/conversations/{conversation_id}/messages/{message_id}/star", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.StarMessage)))
	mux.Handle("DELETE /api/v1/chat/conversations/{conversation_id}/messages/{message_id}/star", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.UnstarMessage)))
	mux.Handle("GET /api/v1/chat/starred-messages", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.ListStarredMessages)))
	mux.Handle("DELETE /api/v1/chat/conversations/{conversation_id}", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.DeleteConversation)))
	mux.Handle("GET /api/v1/chat/unread-count", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.GetUnreadCount)))

	mux.Handle("POST /api/v1/chat/groups", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.CreateGroup)))
	mux.Handle("GET /api/v1/chat/groups/{conversation_id}", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.GetGroup)))
	mux.Handle("PATCH /api/v1/chat/groups/{conversation_id}", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.UpdateGroup)))
	mux.Handle("POST /api/v1/chat/groups/{conversation_id}/members", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.AddGroupMembers)))
	mux.Handle("POST /api/v1/chat/groups/{conversation_id}/join", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.JoinGroup)))
	mux.Handle("DELETE /api/v1/chat/groups/{conversation_id}/members/{user_id}", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.RemoveGroupMember)))
	mux.Handle("POST /api/v1/chat/groups/{conversation_id}/leave", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.LeaveGroup)))
	mux.Handle("POST /api/v1/chat/groups/{conversation_id}/members/{user_id}/role", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.SetGroupMemberRole)))
	mux.Handle("PUT /api/v1/chat/groups/{conversation_id}/nickname", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.SetMyGroupNickname)))

	mux.HandleFunc("GET /api/v1/chat/ws", h.ServeWS)
}

// ListConversations returns the authenticated user's inbox (non-archived).
func (h *Handler) ListConversations(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	query := r.URL.Query()
	result, err := h.service.ListConversations(r.Context(), userID, query.Get("limit"), query.Get("offset"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

// ListArchivedConversations returns conversations this user archived.
func (h *Handler) ListArchivedConversations(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	query := r.URL.Query()
	result, err := h.service.ListArchivedConversations(r.Context(), userID, query.Get("limit"), query.Get("offset"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

// ListConversationMedia returns a WhatsApp-style media gallery tab (image/video/audio/document/links).
func (h *Handler) ListConversationMedia(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	q := r.URL.Query()
	result, err := h.service.ListConversationMedia(r.Context(), service.ListConversationMediaInput{
		UserID:           userID,
		ConversationID:   r.PathValue("conversation_id"),
		Type:             q.Get("type"),
		LimitRaw:         q.Get("limit"),
		CursorRaw:        q.Get("cursor"),
		IncludeCountsRaw: q.Get("include_counts"),
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

// GetPrivateContact returns contact + conversation actions payload for a private chat.
func (h *Handler) GetPrivateContact(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.GetPrivateContact(r.Context(), userID, r.PathValue("conversation_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

// ArchiveConversation hides a conversation from this user's main inbox.
func (h *Handler) ArchiveConversation(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.ArchiveConversation(r.Context(), userID, r.PathValue("conversation_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

// UnarchiveConversation restores a conversation to this user's main inbox.
func (h *Handler) UnarchiveConversation(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.UnarchiveConversation(r.Context(), userID, r.PathValue("conversation_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

// PinConversation pins a chat/group for this user (appears at top of inbox).
func (h *Handler) PinConversation(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.PinConversation(r.Context(), userID, r.PathValue("conversation_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

// UnpinConversation removes the pin so last-activity ordering applies again.
func (h *Handler) UnpinConversation(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.UnpinConversation(r.Context(), userID, r.PathValue("conversation_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

// CreateOrGetConversation finds or creates a private conversation with a friend.
func (h *Handler) CreateOrGetConversation(w http.ResponseWriter, r *http.Request) {
	senderID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req createConversationBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.service.GetOrCreatePrivateConversation(r.Context(), service.GetOrCreatePrivateInput{
		SenderID:   senderID,
		ReceiverID: req.ReceiverID,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}

	status := http.StatusOK
	if result.Created {
		status = http.StatusCreated
	}
	utils.JSON(w, status, result)
}

// ListMessages returns paginated message history for a conversation.
// Query: limit, cursor, direction=after|before|latest
func (h *Handler) ListMessages(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	query := r.URL.Query()
	result, err := h.service.ListMessageHistory(r.Context(), service.ListMessageHistoryInput{
		UserID:         userID,
		ConversationID: r.PathValue("conversation_id"),
		LimitRaw:       query.Get("limit"),
		CursorRaw:      query.Get("cursor"),
		DirectionRaw:   query.Get("direction"),
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

// SearchMessages finds text messages in a conversation (WhatsApp-style in-chat search).
func (h *Handler) SearchMessages(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	query := r.URL.Query()
	result, err := h.service.SearchMessages(r.Context(), service.SearchMessagesInput{
		UserID:             userID,
		ConversationID:     r.PathValue("conversation_id"),
		QueryRaw:           query.Get("q"),
		LimitRaw:           query.Get("limit"),
		CursorRaw:          query.Get("cursor"),
		DateRaw:            query.Get("date"),
		DateFromRaw:        query.Get("date_from"),
		DateToRaw:          query.Get("date_to"),
		TzOffsetMinutesRaw: query.Get("tz_offset_minutes"),
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

// ListMessagesAround returns a small window around a message for search jump.
func (h *Handler) ListMessagesAround(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	query := r.URL.Query()
	result, err := h.service.ListMessagesAround(r.Context(), service.ListMessagesAroundInput{
		UserID:         userID,
		ConversationID: r.PathValue("conversation_id"),
		MessageID:      r.PathValue("message_id"),
		BeforeRaw:      query.Get("before"),
		AfterRaw:       query.Get("after"),
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

// SendMessage sends a text message in an existing private conversation.
func (h *Handler) SendMessage(w http.ResponseWriter, r *http.Request) {
	senderID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req sendMessageBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.service.SendTextMessage(r.Context(), service.SendTextInput{
		SenderID:         senderID,
		ConversationID:   r.PathValue("conversation_id"),
		Content:          req.Content,
		ReplyToMessageID: req.ReplyToMessageID,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}

	h.notifyOutgoingMessage(result)
	utils.JSON(w, http.StatusCreated, result)
}

// SendMediaMessage sends an image, video, audio, or document message referencing previously uploaded media.
func (h *Handler) SendMediaMessage(w http.ResponseWriter, r *http.Request) {
	senderID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req sendMediaMessageBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.service.SendMediaMessage(r.Context(), service.SendMediaInput{
		SenderID:         senderID,
		ConversationID:   r.PathValue("conversation_id"),
		MediaID:          req.MediaID,
		Type:             req.Type,
		DurationSeconds:  req.DurationSeconds,
		ReplyToMessageID: req.ReplyToMessageID,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}

	h.notifyOutgoingMessage(result)
	utils.JSON(w, http.StatusCreated, result)
}

// MarkDelivered acknowledges that the authenticated device received messages
// (after sync / push open). Push send alone never marks delivered.
func (h *Handler) MarkDelivered(w http.ResponseWriter, r *http.Request) {
	recipientID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req markDeliveredBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.service.MarkMessagesDelivered(r.Context(), service.MarkDeliveredInput{
		RecipientID:    recipientID,
		ConversationID: r.PathValue("conversation_id"),
		MessageIDs:     req.MessageIDs,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if h.delivery != nil {
		for _, id := range req.MessageIDs {
			if mid, err := bson.ObjectIDFromHex(id); err == nil {
				h.delivery.CancelFallback(mid, recipientID)
			}
		}
	}

	h.notifyDeliveredBatch(result)
	utils.JSON(w, http.StatusOK, result)
}

// LookupReceiptStatus returns authoritative outgoing receipt status for reconnect recovery.
func (h *Handler) LookupReceiptStatus(w http.ResponseWriter, r *http.Request) {
	senderID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req receiptStatusBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.service.LookupOutgoingReceiptStatus(r.Context(), service.LookupReceiptStatusInput{
		SenderID:       senderID,
		ConversationID: r.PathValue("conversation_id"),
		MessageIDs:     req.MessageIDs,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

// MarkRead marks received messages as read for the authenticated user.
func (h *Handler) MarkRead(w http.ResponseWriter, r *http.Request) {
	readerID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req markReadBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.service.MarkMessagesRead(r.Context(), service.MarkReadInput{
		ReaderID:       readerID,
		ConversationID: r.PathValue("conversation_id"),
		MessageIDs:     req.MessageIDs,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}

	h.notifyReadReceipt(result)
	utils.JSON(w, http.StatusOK, result)
}

// EditMessage updates the caller's own text message and notifies participants.
func (h *Handler) EditMessage(w http.ResponseWriter, r *http.Request) {
	senderID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req editMessageBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	result, err := h.service.EditMessage(r.Context(), service.EditMessageInput{
		SenderID:       senderID,
		ConversationID: r.PathValue("conversation_id"),
		MessageID:      r.PathValue("message_id"),
		Content:        req.Content,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	h.notifyMessageEdited(result)
	utils.JSON(w, http.StatusOK, result.MessageResponse)
}

// DeleteMessages hides messages for the caller (delete for me), or deletes the
// caller's own messages for everyone when for_everyone is true.
func (h *Handler) DeleteMessages(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req deleteMessagesBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.service.DeleteMessages(r.Context(), service.DeleteMessagesInput{
		UserID:         userID,
		ConversationID: r.PathValue("conversation_id"),
		MessageIDs:     req.MessageIDs,
		ForEveryone:    req.ForEveryone,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}

	h.notifyMessageDeleted(result)
	if result.PinDrop != nil {
		h.notifyMessageUnpinned(result.PinDrop)
	}
	utils.JSON(w, http.StatusOK, result)
}

// ForwardMessages copies selected messages to friends / chats with forwarded=true.
func (h *Handler) ForwardMessages(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req forwardMessagesBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	result, err := h.service.ForwardMessages(r.Context(), service.ForwardMessagesInput{
		UserID:                userID,
		SourceConversationID:  req.SourceConversationID,
		MessageIDs:            req.MessageIDs,
		TargetUserIDs:         req.TargetUserIDs,
		TargetConversationIDs: req.TargetConversationIDs,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	for _, target := range result.Targets {
		for _, msg := range target.Messages {
			h.notifyOutgoingMessage(msg)
		}
	}
	utils.JSON(w, http.StatusCreated, result)
}

// ShareContact sends a contact card to one or more friends / chats (WhatsApp-style).
func (h *Handler) ShareContact(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req shareContactBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	result, err := h.service.ShareContact(r.Context(), service.ShareContactInput{
		SenderID:              userID,
		ContactUserID:         req.ContactUserID,
		TargetUserIDs:         req.TargetUserIDs,
		TargetConversationIDs: req.TargetConversationIDs,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	for _, target := range result.Targets {
		for _, msg := range target.Messages {
			h.notifyOutgoingMessage(msg)
		}
	}
	utils.JSON(w, http.StatusCreated, result)
}

// SendContactMessage posts a contact card into the current conversation.
func (h *Handler) SendContactMessage(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req sendContactMessageBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	msg, err := h.service.SendContactMessage(r.Context(), service.SendContactInput{
		SenderID:       userID,
		ConversationID: r.PathValue("conversation_id"),
		ContactUserID:  req.ContactUserID,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	h.notifyOutgoingMessage(msg)
	utils.JSON(w, http.StatusCreated, msg)
}

// PinMessage pins a message for all participants with a duration (24h / 7d / 30d).
func (h *Handler) PinMessage(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req pinMessageBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	result, err := h.service.PinMessage(r.Context(), service.PinMessageInput{
		UserID:         userID,
		ConversationID: r.PathValue("conversation_id"),
		MessageID:      r.PathValue("message_id"),
		Duration:       req.Duration,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	h.notifyMessagePinned(result)
	utils.JSON(w, http.StatusOK, result)
}

// UnpinMessage removes a shared pin. Any participant may unpin.
func (h *Handler) UnpinMessage(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.UnpinMessage(r.Context(), service.UnpinMessageInput{
		UserID:         userID,
		ConversationID: r.PathValue("conversation_id"),
		MessageID:      r.PathValue("message_id"),
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	h.notifyMessageUnpinned(result)
	utils.JSON(w, http.StatusOK, result)
}

// ListPins returns active shared pins for a conversation.
func (h *Handler) ListPins(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	items, err := h.service.ListPinnedMessages(r.Context(), userID, r.PathValue("conversation_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, map[string]any{"items": items})
}

// StarMessage stars a message for the authenticated user only (WhatsApp-style).
func (h *Handler) StarMessage(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.StarMessage(r.Context(), service.StarMessageInput{
		UserID:         userID,
		ConversationID: r.PathValue("conversation_id"),
		MessageID:      r.PathValue("message_id"),
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	h.notifyMessageStarred(result)
	utils.JSON(w, http.StatusOK, result)
}

// UnstarMessage removes the caller's personal star.
func (h *Handler) UnstarMessage(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.UnstarMessage(r.Context(), service.UnstarMessageInput{
		UserID:         userID,
		ConversationID: r.PathValue("conversation_id"),
		MessageID:      r.PathValue("message_id"),
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	h.notifyMessageStarred(result)
	utils.JSON(w, http.StatusOK, result)
}

// ListStarredMessages returns the caller's personal starred messages across chats.
func (h *Handler) ListStarredMessages(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	query := r.URL.Query()
	result, err := h.service.ListStarredMessages(r.Context(), service.ListStarredMessagesInput{
		UserID:         userID,
		ConversationID: query.Get("conversation_id"),
		LimitRaw:       query.Get("limit"),
		OffsetRaw:      query.Get("offset"),
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

// NotifyPinExpired is used by the pin sweeper to fan out expiry events.
func (h *Handler) NotifyPinExpired(results []service.PinMessageResult) {
	for i := range results {
		h.notifyMessageUnpinned(&results[i])
	}
}

// DeleteConversation hides a conversation for the authenticated user only (delete chat for me).
func (h *Handler) DeleteConversation(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	result, err := h.service.DeleteConversationForMe(r.Context(), userID, r.PathValue("conversation_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}

	h.notifyConversationDeleted(result)
	utils.JSON(w, http.StatusOK, result)
}

// GetUnreadCount returns the authenticated user's total unread message count.
func (h *Handler) GetUnreadCount(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	result, err := h.service.GetTotalUnreadCount(r.Context(), userID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

// CreateGroup creates a new group conversation.
func (h *Handler) CreateGroup(w http.ResponseWriter, r *http.Request) {
	creatorID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req createGroupBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	result, err := h.service.CreateGroup(r.Context(), service.CreateGroupInput{
		CreatorID:    creatorID,
		Name:         req.Name,
		Description:  req.Description,
		ImageMediaID: req.ImageMediaID,
		MemberIDs:    req.MemberIDs,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	result.ActorID = creatorID.Hex()
	result.ChangedUserIDs = append([]string{}, req.MemberIDs...)
	h.notifyGroupEvent(appws.EventGroupMemberAdded, result, req.MemberIDs)
	utils.JSON(w, http.StatusCreated, result)
}

// GetGroup returns group details for an active member.
func (h *Handler) GetGroup(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.GetGroup(r.Context(), userID, r.PathValue("conversation_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

// UpdateGroup updates group metadata.
func (h *Handler) UpdateGroup(w http.ResponseWriter, r *http.Request) {
	actorID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req updateGroupBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	result, err := h.service.UpdateGroup(r.Context(), service.UpdateGroupInput{
		ActorID:        actorID,
		ConversationID: r.PathValue("conversation_id"),
		Name:           req.Name,
		Description:    req.Description,
		ImageMediaID:   req.ImageMediaID,
		ClearImage:     req.ClearImage,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	h.notifyGroupEvent(appws.EventGroupUpdated, result, nil)
	utils.JSON(w, http.StatusOK, result)
}

// AddGroupMembers adds members to a group.
func (h *Handler) AddGroupMembers(w http.ResponseWriter, r *http.Request) {
	actorID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req addMembersBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	result, err := h.service.AddGroupMembers(r.Context(), service.GroupMembersInput{
		ActorID:        actorID,
		ConversationID: r.PathValue("conversation_id"),
		MemberIDs:      req.MemberIDs,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	result.ActorID = actorID.Hex()
	result.ChangedUserIDs = append([]string{}, req.MemberIDs...)
	h.notifyGroupEvent(appws.EventGroupMemberAdded, result, req.MemberIDs)
	utils.JSON(w, http.StatusOK, result)
}

// JoinGroup lets any authenticated user join an active group.
func (h *Handler) JoinGroup(w http.ResponseWriter, r *http.Request) {
	actorID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.JoinGroup(
		r.Context(),
		actorID,
		r.PathValue("conversation_id"),
	)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	result.ActorID = actorID.Hex()
	result.ChangedUserIDs = []string{actorID.Hex()}
	h.notifyGroupEvent(appws.EventGroupMemberAdded, result, []string{actorID.Hex()})
	utils.JSON(w, http.StatusOK, result)
}

// RemoveGroupMember removes a member from a group.
func (h *Handler) RemoveGroupMember(w http.ResponseWriter, r *http.Request) {
	actorID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	removedUserID := r.PathValue("user_id")
	result, err := h.service.RemoveGroupMember(r.Context(), service.GroupMemberActionInput{
		ActorID:        actorID,
		ConversationID: r.PathValue("conversation_id"),
		UserID:         removedUserID,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	result.ActorID = actorID.Hex()
	result.ChangedUserIDs = []string{removedUserID}
	h.notifyGroupEvent(appws.EventGroupMemberRemoved, result, []string{removedUserID})
	utils.JSON(w, http.StatusOK, result)
}

// LeaveGroup lets the authenticated user leave a group.
func (h *Handler) LeaveGroup(w http.ResponseWriter, r *http.Request) {
	actorID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.LeaveGroup(r.Context(), service.LeaveGroupInput{
		ActorID:        actorID,
		ConversationID: r.PathValue("conversation_id"),
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	result.ActorID = actorID.Hex()
	result.ChangedUserIDs = []string{actorID.Hex()}
	h.notifyGroupEvent(appws.EventGroupMemberLeft, result, []string{actorID.Hex()})
	utils.JSON(w, http.StatusOK, result)
}

// SetGroupMemberRole promotes or demotes a member.
func (h *Handler) SetGroupMemberRole(w http.ResponseWriter, r *http.Request) {
	actorID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req setRoleBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	result, err := h.service.SetGroupMemberRole(r.Context(), service.GroupMemberActionInput{
		ActorID:        actorID,
		ConversationID: r.PathValue("conversation_id"),
		UserID:         r.PathValue("user_id"),
		Role:           req.Role,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	h.notifyGroupEvent(appws.EventGroupUpdated, result, nil)
	utils.JSON(w, http.StatusOK, result)
}

// SetMyGroupNickname sets or clears the authenticated user's nickname in a group.
func (h *Handler) SetMyGroupNickname(w http.ResponseWriter, r *http.Request) {
	actorID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req nicknameBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	result, err := h.service.SetMyGroupNickname(r.Context(), service.SetGroupNicknameInput{
		ActorID:        actorID,
		ConversationID: r.PathValue("conversation_id"),
		Nickname:       req.Nickname,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	h.notifyGroupEvent(appws.EventGroupUpdated, result, nil)
	utils.JSON(w, http.StatusOK, result)
}

// notifyOutgoingMessage fans out message.sent to the sender and message.new to recipients
// (used by HTTP forward; live typing send still goes through the WebSocket client).
func (h *Handler) notifyOutgoingMessage(msg *service.MessageResponse) {
	if h.hub == nil || msg == nil {
		return
	}
	sentEnv, err := appws.NewDataEnvelope(appws.EventMessageSent, msg)
	if err != nil {
		return
	}
	sentPayload, err := appws.EncodeEnvelope(sentEnv)
	if err != nil {
		return
	}
	if senderID, err := bson.ObjectIDFromHex(msg.SenderID); err == nil {
		_ = h.hub.SendToUser(senderID, sentPayload)
	}

	if msg.ReceiverID != "" {
		newPayload, err := h.service.BuildMessageNewPayload(rContextBackground(), msg)
		if err != nil {
			return
		}
		newEnv, err := appws.NewDataEnvelope(appws.EventMessageNew, newPayload)
		if err != nil {
			return
		}
		payload, err := appws.EncodeEnvelope(newEnv)
		if err != nil {
			return
		}
		if receiverID, err := bson.ObjectIDFromHex(msg.ReceiverID); err == nil {
			if h.hub.SendMessageNewToUser(receiverID, msg.ID, payload) == 0 {
				h.PushNewMessage(receiverID, msg)
				return
			}
			// Do not mark delivered on WS enqueue — client ACK / JPush 送达 only.
			if h.hub.ShouldPushMessage(receiverID, msg.ConversationID) {
				h.PushNewMessageTray(receiverID, msg)
			} else {
				h.SchedulePushFallback(receiverID, msg)
			}
		}
		return
	}

	senderID, err := bson.ObjectIDFromHex(msg.SenderID)
	if err != nil {
		return
	}
	recipients, err := h.service.ListGroupRecipientIDs(rContextBackground(), msg.ConversationID, senderID)
	if err != nil {
		return
	}
	for _, recipientID := range recipients {
		newPayload, err := h.service.BuildMessageNewPayload(rContextBackground(), msg, recipientID)
		if err != nil {
			continue
		}
		newEnv, err := appws.NewDataEnvelope(appws.EventMessageNew, newPayload)
		if err != nil {
			continue
		}
		payload, err := appws.EncodeEnvelope(newEnv)
		if err != nil {
			continue
		}
		if h.hub.SendMessageNewToUser(recipientID, msg.ID, payload) == 0 {
			h.PushNewMessage(recipientID, msg)
			continue
		}
		if h.hub.ShouldPushMessage(recipientID, msg.ConversationID) {
			h.PushNewMessageTray(recipientID, msg)
		} else {
			h.SchedulePushFallback(recipientID, msg)
		}
	}
}

// SchedulePushFallback implements delayed tray push when presence suppresses (B3).
func (h *Handler) SchedulePushFallback(recipientID bson.ObjectID, msg *service.MessageResponse) {
	h.schedulePushFallback(recipientID, msg)
}

func (h *Handler) schedulePushFallback(recipientID bson.ObjectID, msg *service.MessageResponse) {
	if h == nil || h.fallback == nil || msg == nil || recipientID.IsZero() {
		return
	}
	mid, err := bson.ObjectIDFromHex(msg.ID)
	if err != nil {
		return
	}
	cid, err := bson.ObjectIDFromHex(msg.ConversationID)
	if err != nil {
		return
	}
	payload := messagePushPayload(msg)
	payload.UserID = recipientID.Hex()
	h.fallback.Schedule(recipientID, notify.ConversationMessageRef{
		MessageID: mid, ConversationID: cid, Group: msg.ReceiverID == "",
	}, payload)
}

func (h *Handler) notifySingleDelivered(receipt *service.DeliveredReceipt) {
	if h.hub == nil || receipt == nil || !receipt.Changed || receipt.MessageID == "" {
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
	env, err := appws.NewDataEnvelope(appws.EventMessageDelivered, data)
	if err != nil {
		return
	}
	payload, err := appws.EncodeEnvelope(env)
	if err != nil {
		return
	}
	if oid, err := bson.ObjectIDFromHex(receipt.SenderID); err == nil {
		_ = h.hub.SendToUser(oid, payload)
	}
}

func rContextBackground() context.Context {
	return context.Background()
}

func (h *Handler) notifyMessageEdited(result *service.EditMessageResult) {
	if h.hub == nil || result == nil || result.MessageResponse == nil {
		return
	}
	env, err := appws.NewDataEnvelope(appws.EventMessageEdited, result.MessageResponse)
	if err != nil {
		return
	}
	payload, err := appws.EncodeEnvelope(env)
	if err != nil {
		return
	}
	notified := map[string]struct{}{}
	for _, raw := range result.ParticipantIDs {
		if raw == "" {
			continue
		}
		if _, ok := notified[raw]; ok {
			continue
		}
		if oid, err := bson.ObjectIDFromHex(raw); err == nil {
			_ = h.hub.SendToUser(oid, payload)
			notified[raw] = struct{}{}
		}
	}
}

func (h *Handler) notifyMessagePinned(result *service.PinMessageResult) {
	if h.hub == nil || result == nil {
		return
	}
	data := map[string]any{
		"conversation_id": result.ConversationID,
		"pinned":          result.Pinned,
		"pinned_messages": result.PinnedMessages,
	}
	if result.MessageID != "" {
		data["message_id"] = result.MessageID
	}
	env, err := appws.NewDataEnvelope(appws.EventMessagePinned, data)
	if err != nil {
		return
	}
	payload, err := appws.EncodeEnvelope(env)
	if err != nil {
		return
	}
	h.sendToParticipantIDs(result.ParticipantIDs, payload)
}

func (h *Handler) notifyMessageUnpinned(result *service.PinMessageResult) {
	if h.hub == nil || result == nil {
		return
	}
	data := map[string]any{
		"conversation_id": result.ConversationID,
		"unpinned":        true,
		"reason":          result.Reason,
		"pinned_messages": result.PinnedMessages,
	}
	if result.MessageID != "" {
		data["message_id"] = result.MessageID
	}
	if len(result.MessageIDs) > 0 {
		data["message_ids"] = result.MessageIDs
	}
	env, err := appws.NewDataEnvelope(appws.EventMessageUnpinned, data)
	if err != nil {
		return
	}
	payload, err := appws.EncodeEnvelope(env)
	if err != nil {
		return
	}
	h.sendToParticipantIDs(result.ParticipantIDs, payload)
}

func (h *Handler) notifyMessageStarred(result *service.StarMessageResult) {
	if h.hub == nil || result == nil {
		return
	}
	eventType := appws.EventMessageStarred
	if !result.Starred {
		eventType = appws.EventMessageUnstarred
	}
	env, err := appws.NewDataEnvelope(eventType, result)
	if err != nil {
		return
	}
	payload, err := appws.EncodeEnvelope(env)
	if err != nil {
		return
	}
	if oid, err := bson.ObjectIDFromHex(result.UserID); err == nil {
		_ = h.hub.SendToUser(oid, payload)
	}
}

func (h *Handler) sendToParticipantIDs(ids []string, payload []byte) {
	notified := map[string]struct{}{}
	for _, raw := range ids {
		if raw == "" {
			continue
		}
		if _, ok := notified[raw]; ok {
			continue
		}
		if oid, err := bson.ObjectIDFromHex(raw); err == nil {
			_ = h.hub.SendToUser(oid, payload)
			notified[raw] = struct{}{}
		}
	}
}

func (h *Handler) notifyMessageDeleted(result *service.DeleteMessagesResult) {
	if h.hub == nil || result == nil || len(result.MessageIDs) == 0 {
		return
	}
	data := map[string]any{
		"conversation_id": result.ConversationID,
		"message_ids":     result.MessageIDs,
		"deleted_at":      result.DeletedAt,
		"user_id":         result.UserID,
		"for_everyone":    result.ForEveryone,
	}
	env, err := appws.NewDataEnvelope(appws.EventMessageDeleted, data)
	if err != nil {
		return
	}
	payload, err := appws.EncodeEnvelope(env)
	if err != nil {
		return
	}
	if result.ForEveryone {
		notified := map[string]struct{}{}
		for _, raw := range result.ParticipantIDs {
			if raw == "" {
				continue
			}
			if _, ok := notified[raw]; ok {
				continue
			}
			if oid, err := bson.ObjectIDFromHex(raw); err == nil {
				_ = h.hub.SendToUser(oid, payload)
				notified[raw] = struct{}{}
			}
		}
		return
	}
	if oid, err := bson.ObjectIDFromHex(result.UserID); err == nil {
		_ = h.hub.SendToUser(oid, payload)
	}
}

func (h *Handler) notifyConversationDeleted(result *service.DeleteConversationResult) {
	if h.hub == nil || result == nil {
		return
	}
	env, err := appws.NewDataEnvelope(appws.EventConversationDeleted, map[string]any{
		"conversation_id": result.ConversationID,
		"deleted_at":      result.DeletedAt,
		"user_id":         result.UserID,
	})
	if err != nil {
		return
	}
	payload, err := appws.EncodeEnvelope(env)
	if err != nil {
		return
	}
	if oid, err := bson.ObjectIDFromHex(result.UserID); err == nil {
		_ = h.hub.SendToUser(oid, payload)
	}
}

func (h *Handler) notifyDeliveredBatch(result *service.DeliveredBatchReceipt) {
	if h.hub == nil || result == nil {
		return
	}
	for i := range result.Items {
		item := result.Items[i]
		if !item.Changed || item.MessageID == "" {
			continue
		}
		data := map[string]any{
			"conversation_id": item.ConversationID,
			"message_id":      item.MessageID,
			"delivered_at":    item.DeliveredAt,
		}
		if item.UserID != "" {
			data["user_id"] = item.UserID
		}
		env, err := appws.NewDataEnvelope(appws.EventMessageDelivered, data)
		if err != nil {
			continue
		}
		payload, err := appws.EncodeEnvelope(env)
		if err != nil {
			continue
		}
		if oid, err := bson.ObjectIDFromHex(item.SenderID); err == nil {
			_ = h.hub.SendToUser(oid, payload)
		}
	}
}

func (h *Handler) notifyReadReceipt(result *service.ReadReceipt) {
	if h.hub == nil || result == nil || len(result.MessageIDs) == 0 {
		return
	}
	data := map[string]any{
		"conversation_id": result.ConversationID,
		"message_ids":     result.MessageIDs,
		"read_at":         result.ReadAt,
		"unread_count":    result.UnreadCount,
	}
	if result.UserID != "" {
		data["user_id"] = result.UserID
	}
	env, err := appws.NewDataEnvelope(appws.EventMessageRead, data)
	if err != nil {
		return
	}
	payload, err := appws.EncodeEnvelope(env)
	if err != nil {
		return
	}
	notified := map[string]struct{}{}
	notify := func(raw string) {
		if raw == "" {
			return
		}
		if _, ok := notified[raw]; ok {
			return
		}
		if oid, err := bson.ObjectIDFromHex(raw); err == nil {
			_ = h.hub.SendToUser(oid, payload)
			notified[raw] = struct{}{}
		}
	}
	notify(result.SenderID)
	for _, id := range result.SenderIDs {
		notify(id)
	}
	notify(result.ReaderID)
}

func (h *Handler) notifyGroupEvent(eventType string, group *service.GroupResponse, extraUserIDs []string) {
	if h.hub == nil || group == nil {
		return
	}
	notified := map[string]struct{}{}
	notifyUser := func(raw string) {
		if raw == "" {
			return
		}
		if _, ok := notified[raw]; ok {
			return
		}
		oid, err := bson.ObjectIDFromHex(raw)
		if err != nil {
			return
		}
		// Each recipient gets my_role / can_message for themselves, not the actor.
		personalized := group.PersonalizeForViewer(raw)
		env, err := appws.NewDataEnvelope(eventType, personalized)
		if err != nil {
			return
		}
		payload, err := appws.EncodeEnvelope(env)
		if err != nil {
			return
		}
		_ = h.hub.SendToUser(oid, payload)
		notified[raw] = struct{}{}
	}
	for _, id := range group.Participants {
		notifyUser(id)
	}
	for _, id := range group.ChangedUserIDs {
		notifyUser(id)
	}
	for _, id := range extraUserIDs {
		notifyUser(id)
	}
	h.pushGroupMembership(eventType, group, extraUserIDs)
}

func (h *Handler) pushGroupMembership(eventType string, group *service.GroupResponse, extraUserIDs []string) {
	if h == nil || h.push == nil || group == nil {
		return
	}
	var pushType string
	switch eventType {
	case appws.EventGroupMemberAdded:
		pushType = notify.TypeGroupAdded
	case appws.EventGroupMemberRemoved:
		pushType = notify.TypeGroupRemoved
	default:
		return
	}
	targets := make([]bson.ObjectID, 0, len(extraUserIDs))
	seen := map[string]struct{}{}
	for _, raw := range extraUserIDs {
		raw = strings.TrimSpace(raw)
		if raw == "" || raw == group.ActorID {
			// Skip self-join; actor already knows they joined/created.
			continue
		}
		if _, ok := seen[raw]; ok {
			continue
		}
		oid, err := bson.ObjectIDFromHex(raw)
		if err != nil {
			continue
		}
		seen[raw] = struct{}{}
		targets = append(targets, oid)
	}
	if len(targets) == 0 {
		return
	}
	notify.Async(h.push, targets, notify.PushPayload{
		Type:           pushType,
		ConversationID: group.ID,
		GroupName:      group.Name,
		UserID:         group.ActorID,
	})
}

func messagePushPayload(msg *service.MessageResponse) notify.PushPayload {
	if msg == nil {
		return notify.PushPayload{}
	}
	filename := ""
	if msg.Filename != nil {
		filename = *msg.Filename
	}
	senderName := ""
	senderID := msg.SenderID
	if msg.Sender != nil {
		dn, un := "", ""
		if msg.Sender.DisplayName != nil {
			dn = *msg.Sender.DisplayName
		}
		if msg.Sender.Username != nil {
			un = *msg.Sender.Username
		}
		senderName = notify.DisplayName(dn, un)
		if msg.Sender.UserID != "" {
			senderID = msg.Sender.UserID
		}
	}
	return notify.PushPayload{
		Type:           notify.TypeNewMessage,
		ConversationID: msg.ConversationID,
		MessageID:      msg.ID,
		MessageType:    msg.MessageType,
		Preview:        notify.MessagePreviewText(msg.MessageType, msg.Content, filename),
		SenderID:       senderID,
		SenderName:     senderName,
	}
}

// ServeWS upgrades to a WebSocket after JWT authentication.
func (h *Handler) ServeWS(w http.ResponseWriter, r *http.Request) {
	userID, err := appws.AuthenticateRequest(r, h.tokens)
	if err != nil {
		utils.Error(w, http.StatusUnauthorized, err.Error())
		return
	}
	appws.ServeWS(h.hub, h.service, userID, w, r)
}

func decodeJSON(r *http.Request, dst any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst)
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidInput),
		errors.Is(err, service.ErrSelfConversation):
		utils.Error(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, service.ErrUserNotFound),
		errors.Is(err, service.ErrConversationNotFound),
		errors.Is(err, service.ErrMessageNotFound),
		errors.Is(err, service.ErrMediaNotFound):
		utils.Error(w, http.StatusNotFound, err.Error())
	case errors.Is(err, service.ErrNotFriends),
		errors.Is(err, service.ErrForbidden):
		utils.Error(w, http.StatusForbidden, err.Error())
	default:
		utils.Error(w, http.StatusInternalServerError, "internal server error")
	}
}
