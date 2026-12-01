package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"apis.iuqt/internal/middleware"
	"apis.iuqt/internal/modules/auth/token"
	"apis.iuqt/internal/modules/chat/service"
	appws "apis.iuqt/internal/websocket"
	"apis.iuqt/pkg/utils"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Handler holds HTTP handlers for chat endpoints.
type Handler struct {
	service *service.Service
	tokens  *token.Manager
	hub     *appws.Hub
}

// New creates a chat HTTP handler.
// hub may be nil only in tests that do not exercise WebSocket routes.
func New(svc *service.Service, tokens *token.Manager, hub *appws.Hub) *Handler {
	return &Handler{service: svc, tokens: tokens, hub: hub}
}

type createConversationBody struct {
	ReceiverID string `json:"receiver_id"`
}

type sendMessageBody struct {
	Content string `json:"content"`
}

type sendMediaMessageBody struct {
	MediaID         string `json:"media_id"`
	Type            string `json:"type"`
	DurationSeconds *int   `json:"duration_seconds"`
}

type markReadBody struct {
	MessageIDs []string `json:"message_ids"`
}

// RegisterRoutes mounts authenticated chat routes on the mux.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/chat/conversations", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.ListConversations)))
	mux.Handle("POST /api/v1/chat/conversations", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.CreateOrGetConversation)))
	mux.Handle("GET /api/v1/chat/conversations/{conversation_id}/messages", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.ListMessages)))
	mux.Handle("POST /api/v1/chat/conversations/{conversation_id}/messages", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.SendMessage)))
	mux.Handle("POST /api/v1/chat/conversations/{conversation_id}/messages/media", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.SendMediaMessage)))
	mux.Handle("POST /api/v1/chat/conversations/{conversation_id}/read", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.MarkRead)))
	mux.Handle("GET /api/v1/chat/unread-count", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.GetUnreadCount)))
	mux.HandleFunc("GET /api/v1/chat/ws", h.ServeWS)
}

// ListConversations returns the authenticated user's private conversation list.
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
		SenderID:       senderID,
		ConversationID: r.PathValue("conversation_id"),
		Content:        req.Content,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}

	utils.JSON(w, http.StatusCreated, result)
}

// SendMediaMessage sends an image, video, or audio message referencing previously uploaded media.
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
		SenderID:        senderID,
		ConversationID:  r.PathValue("conversation_id"),
		MediaID:         req.MediaID,
		Type:            req.Type,
		DurationSeconds: req.DurationSeconds,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}

	utils.JSON(w, http.StatusCreated, result)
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

func (h *Handler) notifyReadReceipt(result *service.ReadReceipt) {
	if h.hub == nil || result == nil || len(result.MessageIDs) == 0 {
		return
	}
	env, err := appws.NewDataEnvelope(appws.EventMessageRead, map[string]any{
		"conversation_id": result.ConversationID,
		"message_ids":     result.MessageIDs,
		"read_at":         result.ReadAt,
		"unread_count":    result.UnreadCount,
	})
	if err != nil {
		return
	}
	payload, err := appws.EncodeEnvelope(env)
	if err != nil {
		return
	}
	if result.SenderID != "" {
		if senderID, err := bson.ObjectIDFromHex(result.SenderID); err == nil {
			_ = h.hub.SendToUser(senderID, payload)
		}
	}
	if result.ReaderID != "" {
		if readerID, err := bson.ObjectIDFromHex(result.ReaderID); err == nil {
			_ = h.hub.SendToUser(readerID, payload)
		}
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
