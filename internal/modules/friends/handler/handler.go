package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"apis.iuqt/internal/middleware"
	"apis.iuqt/internal/modules/auth/token"
	"apis.iuqt/internal/modules/friends/service"
	"apis.iuqt/internal/realtime"
	"apis.iuqt/pkg/utils"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Handler holds HTTP handlers for friendship endpoints.
type Handler struct {
	service  *service.Service
	tokens   *token.Manager
	realtime *realtime.Social
}

// New creates a friends HTTP handler.
func New(svc *service.Service, tokens *token.Manager) *Handler {
	return &Handler{service: svc, tokens: tokens}
}

// SetRealtime attaches live friendship notifications. Nil leaves HTTP behavior unchanged.
func (h *Handler) SetRealtime(rt *realtime.Social) {
	if h == nil {
		return
	}
	h.realtime = rt
}

type sendRequestBody struct {
	ReceiverID string `json:"receiver_id"`
}

type blockUserBody struct {
	UserID string `json:"user_id"`
}

type nicknameBody struct {
	Nickname string `json:"nickname"`
}

// RegisterRoutes mounts authenticated friends routes on the mux.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/friends/requests", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.SendRequest)))
	mux.Handle("GET /api/v1/friends/requests/received", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.ListReceived)))
	mux.Handle("GET /api/v1/friends/requests/sent", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.ListSent)))
	mux.Handle("POST /api/v1/friends/requests/{request_id}/accept", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.AcceptRequest)))
	mux.Handle("POST /api/v1/friends/requests/{request_id}/reject", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.RejectRequest)))
	mux.Handle("DELETE /api/v1/friends/requests/{request_id}", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.CancelRequest)))
	mux.Handle("GET /api/v1/friends", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.ListFriends)))
	mux.Handle("DELETE /api/v1/friends/{user_id}", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.RemoveFriend)))
	// Use /nicknames/{user_id} (not /{user_id}/nickname) to avoid ServeMux conflict with /requests/{request_id}.
	mux.Handle("PUT /api/v1/friends/nicknames/{user_id}", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.SetNickname)))
	mux.Handle("DELETE /api/v1/friends/nicknames/{user_id}", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.ClearNickname)))
	mux.Handle("GET /api/v1/friends/status/{user_id}", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.FriendshipStatus)))
	mux.Handle("POST /api/v1/friends/block", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.BlockUser)))
	mux.Handle("DELETE /api/v1/friends/block/{user_id}", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.UnblockUser)))
	mux.Handle("GET /api/v1/friends/blocked", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.ListBlocked)))
}

// SendRequest creates a pending friend request to the given receiver.
func (h *Handler) SendRequest(w http.ResponseWriter, r *http.Request) {
	senderID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req sendRequestBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.service.SendRequest(r.Context(), service.SendRequestInput{
		SenderID:   senderID,
		ReceiverID: req.ReceiverID,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}

	if h.realtime != nil {
		if receiverID, err := bson.ObjectIDFromHex(result.ReceiverID); err == nil {
			h.realtime.RequestReceived(r.Context(), senderID, receiverID, result.ID, result.CreatedAt)
		}
	}
	utils.JSON(w, http.StatusCreated, result)
}

// ListReceived returns pending friend requests received by the authenticated user.
func (h *Handler) ListReceived(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	items, err := h.service.ListReceivedRequests(r.Context(), userID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, map[string]any{"items": items})
}

// ListSent returns pending friend requests sent by the authenticated user.
func (h *Handler) ListSent(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	items, err := h.service.ListSentRequests(r.Context(), userID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, map[string]any{"items": items})
}

// AcceptRequest accepts a pending friend request as the receiver.
func (h *Handler) AcceptRequest(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	result, err := h.service.AcceptRequest(r.Context(), userID, r.PathValue("request_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if h.realtime != nil {
		if senderID, err := bson.ObjectIDFromHex(result.SenderID); err == nil {
			h.realtime.RequestAccepted(r.Context(), senderID, userID, result.ID)
		}
	}
	utils.JSON(w, http.StatusOK, result)
}

// RejectRequest rejects a pending friend request as the receiver.
func (h *Handler) RejectRequest(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	result, err := h.service.RejectRequest(r.Context(), userID, r.PathValue("request_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	h.notifyRequestClosed(result, false)
	utils.JSON(w, http.StatusOK, result)
}

// CancelRequest cancels a pending outgoing friend request as the sender.
func (h *Handler) CancelRequest(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	result, err := h.service.CancelRequest(r.Context(), userID, r.PathValue("request_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	h.notifyRequestClosed(result, true)
	utils.JSON(w, http.StatusOK, result)
}

// ListFriends returns accepted friends for the authenticated user.
func (h *Handler) ListFriends(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	query := r.URL.Query()
	result, err := h.service.ListFriends(r.Context(), userID, query.Get("limit"), query.Get("offset"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

// RemoveFriend removes an existing friendship.
func (h *Handler) RemoveFriend(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	otherID, err := bson.ObjectIDFromHex(r.PathValue("user_id"))
	if err != nil {
		utils.Error(w, http.StatusBadRequest, "user_id must be a valid ObjectID")
		return
	}
	if err := h.service.RemoveFriend(r.Context(), userID, otherID.Hex()); err != nil {
		writeServiceError(w, err)
		return
	}
	if h.realtime != nil {
		h.realtime.FriendRemoved(userID, otherID)
	}
	utils.JSON(w, http.StatusOK, map[string]string{"message": "friendship removed"})
}

// FriendshipStatus returns the relationship with another user.
func (h *Handler) FriendshipStatus(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	result, err := h.service.FriendshipStatus(r.Context(), userID, r.PathValue("user_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

// SetNickname sets or clears a private contact nickname for another user.
func (h *Handler) SetNickname(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req nicknameBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.service.SetContactNickname(r.Context(), userID, r.PathValue("user_id"), req.Nickname)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	h.notifyContactNickname(userID, result)
	utils.JSON(w, http.StatusOK, result)
}

// ClearNickname removes a private contact nickname.
func (h *Handler) ClearNickname(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	targetRaw := r.PathValue("user_id")
	if err := h.service.ClearContactNickname(r.Context(), userID, targetRaw); err != nil {
		writeServiceError(w, err)
		return
	}
	h.notifyContactNickname(userID, &service.NicknameResponse{UserID: targetRaw, Nickname: nil})
	utils.JSON(w, http.StatusOK, map[string]string{"message": "nickname cleared"})
}

// BlockUser blocks the given user.
func (h *Handler) BlockUser(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req blockUserBody
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.service.BlockUser(r.Context(), userID, req.UserID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if h.realtime != nil {
		if blockedID, err := bson.ObjectIDFromHex(result.ID); err == nil {
			h.realtime.Blocked(userID, blockedID)
		}
	}
	utils.JSON(w, http.StatusCreated, result)
}

// UnblockUser removes a block of the given user.
func (h *Handler) UnblockUser(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	otherID, err := bson.ObjectIDFromHex(r.PathValue("user_id"))
	if err != nil {
		utils.Error(w, http.StatusBadRequest, "user_id must be a valid ObjectID")
		return
	}
	if err := h.service.UnblockUser(r.Context(), userID, otherID.Hex()); err != nil {
		writeServiceError(w, err)
		return
	}
	if h.realtime != nil {
		h.realtime.Unblocked(r.Context(), userID, otherID)
	}
	utils.JSON(w, http.StatusOK, map[string]string{"message": "user unblocked"})
}

// ListBlocked returns users blocked by the authenticated user.
func (h *Handler) ListBlocked(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	query := r.URL.Query()
	result, err := h.service.ListBlocked(r.Context(), userID, query.Get("limit"), query.Get("offset"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

func (h *Handler) notifyRequestClosed(result *service.FriendRequestResponse, cancelled bool) {
	if h == nil || h.realtime == nil || result == nil {
		return
	}
	senderID, err1 := bson.ObjectIDFromHex(result.SenderID)
	receiverID, err2 := bson.ObjectIDFromHex(result.ReceiverID)
	if err1 != nil || err2 != nil {
		return
	}
	if cancelled {
		h.realtime.RequestCancelled(senderID, receiverID, result.ID)
		return
	}
	h.realtime.RequestRejected(senderID, receiverID, result.ID)
}

func (h *Handler) notifyContactNickname(ownerID bson.ObjectID, result *service.NicknameResponse) {
	if h == nil || h.realtime == nil || result == nil {
		return
	}
	targetID, err := bson.ObjectIDFromHex(result.UserID)
	if err != nil {
		return
	}
	h.realtime.ContactNicknameUpdated(ownerID, targetID, result.Nickname)
}

func decodeJSON(r *http.Request, dst any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst)
}

func writeServiceError(w http.ResponseWriter, err error) {
	var incoming *service.IncomingRequestError
	if errors.As(err, &incoming) {
		utils.JSON(w, http.StatusConflict, map[string]string{
			"error":      incoming.Error(),
			"request_id": incoming.RequestID,
			"status":     "request_received",
		})
		return
	}

	switch {
	case errors.Is(err, service.ErrInvalidInput),
		errors.Is(err, service.ErrSelfRequest),
		errors.Is(err, service.ErrSelfBlock):
		utils.Error(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, service.ErrUserNotFound),
		errors.Is(err, service.ErrRequestNotFound),
		errors.Is(err, service.ErrFriendshipNotFound),
		errors.Is(err, service.ErrBlockNotFound):
		utils.Error(w, http.StatusNotFound, err.Error())
	case errors.Is(err, service.ErrForbidden),
		errors.Is(err, service.ErrBlocked):
		utils.Error(w, http.StatusForbidden, err.Error())
	case errors.Is(err, service.ErrNotPending):
		utils.Error(w, http.StatusConflict, err.Error())
	case errors.Is(err, service.ErrAlreadyFriends),
		errors.Is(err, service.ErrRequestAlreadyPending),
		errors.Is(err, service.ErrIncomingRequestPending),
		errors.Is(err, service.ErrAlreadyBlocked):
		utils.Error(w, http.StatusConflict, err.Error())
	default:
		utils.Error(w, http.StatusInternalServerError, "internal server error")
	}
}
