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

type deleteMessagesBody struct {
	MessageIDs  []string `json:"message_ids"`
	ForEveryone bool     `json:"for_everyone"`
}

type editMessageBody struct {
	Content string `json:"content"`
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
	mux.Handle("POST /api/v1/chat/conversations/{conversation_id}/read", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.MarkRead)))
	mux.Handle("POST /api/v1/chat/conversations/{conversation_id}/messages/delete", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.DeleteMessages)))
	mux.Handle("PATCH /api/v1/chat/conversations/{conversation_id}/messages/{message_id}", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.EditMessage)))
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
		UserID:         userID,
		ConversationID: r.PathValue("conversation_id"),
		QueryRaw:       query.Get("q"),
		LimitRaw:       query.Get("limit"),
		CursorRaw:      query.Get("cursor"),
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
	utils.JSON(w, http.StatusOK, result)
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
	notify := func(raw string) {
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
		notify(id)
	}
	for _, id := range group.ChangedUserIDs {
		notify(id)
	}
	for _, id := range extraUserIDs {
		notify(id)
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
