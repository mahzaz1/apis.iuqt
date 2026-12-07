package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"apis.iuqt/internal/middleware"
	"apis.iuqt/internal/modules/auth/token"
	"apis.iuqt/internal/modules/live/service"
	"apis.iuqt/pkg/utils"
)

// Handler holds HTTP handlers for calling endpoints.
type Handler struct {
	service *service.Service
	tokens  *token.Manager
}

// New creates a live/calls HTTP handler.
func New(svc *service.Service, tokens *token.Manager) *Handler {
	return &Handler{service: svc, tokens: tokens}
}

type startPrivateBody struct {
	CalleeID        string `json:"callee_id"`
	MediaMode       string `json:"media_mode"`
	ClientRequestID string `json:"client_request_id"`
}

type startGroupBody struct {
	ConversationID  string   `json:"conversation_id"`
	MediaMode       string   `json:"media_mode"`
	InviteeIDs      []string `json:"invitee_ids"`
	ClientRequestID string   `json:"client_request_id"`
}

type mediaModeBody struct {
	MediaMode string `json:"media_mode"`
}

type signalBody struct {
	Muted  *bool `json:"muted"`
	Camera *bool `json:"camera_on"`
}

type addParticipantsBody struct {
	UserIDs []string `json:"user_ids"`
}

// RegisterRoutes mounts call routes.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/calls", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.StartPrivate)))
	mux.Handle("POST /api/v1/calls/group", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.StartGroup)))
	mux.Handle("GET /api/v1/calls/active", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.GetActive)))
	mux.Handle("GET /api/v1/calls/history", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.ListHistory)))
	mux.Handle("GET /api/v1/calls/{call_id}", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.GetCall)))
	mux.Handle("POST /api/v1/calls/{call_id}/accept", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.Accept)))
	mux.Handle("POST /api/v1/calls/{call_id}/join", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.Join)))
	mux.Handle("POST /api/v1/calls/{call_id}/participants", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.AddParticipants)))
	mux.Handle("POST /api/v1/calls/{call_id}/decline", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.Decline)))
	mux.Handle("POST /api/v1/calls/{call_id}/cancel", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.Cancel)))
	mux.Handle("POST /api/v1/calls/{call_id}/leave", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.Leave)))
	mux.Handle("POST /api/v1/calls/{call_id}/end", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.End)))
	mux.Handle("POST /api/v1/calls/{call_id}/token", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.Token)))
	mux.Handle("POST /api/v1/calls/{call_id}/media-mode", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.MediaMode)))
	mux.Handle("POST /api/v1/calls/{call_id}/signal", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.Signal)))
	mux.HandleFunc("POST /api/v1/livekit/webhook", h.Webhook)
}

func (h *Handler) StartPrivate(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var body startPrivateBody
	if err := decodeJSON(r, &body); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	result, err := h.service.StartPrivateCall(r.Context(), service.StartPrivateInput{
		CallerID: userID, CalleeID: body.CalleeID, MediaMode: body.MediaMode, ClientRequestID: body.ClientRequestID,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	status := http.StatusCreated
	if result.LiveKit == nil {
		status = http.StatusOK // busy ended immediately
	}
	utils.JSON(w, status, result)
}

func (h *Handler) StartGroup(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var body startGroupBody
	if err := decodeJSON(r, &body); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	result, err := h.service.StartGroupCall(r.Context(), service.StartGroupInput{
		ActorID: userID, ConversationID: body.ConversationID, MediaMode: body.MediaMode,
		InviteeIDs: body.InviteeIDs, ClientRequestID: body.ClientRequestID,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusCreated, result)
}

func (h *Handler) Accept(w http.ResponseWriter, r *http.Request) {
	uid, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.AcceptCall(r.Context(), uid, r.PathValue("call_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

func (h *Handler) Join(w http.ResponseWriter, r *http.Request) {
	uid, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.JoinCall(r.Context(), uid, r.PathValue("call_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

func (h *Handler) AddParticipants(w http.ResponseWriter, r *http.Request) {
	uid, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var body addParticipantsBody
	if err := decodeJSON(r, &body); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	result, err := h.service.AddParticipants(r.Context(), service.AddParticipantsInput{
		ActorID: uid, CallID: r.PathValue("call_id"), UserIDs: body.UserIDs,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

func (h *Handler) Decline(w http.ResponseWriter, r *http.Request) {
	uid, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.DeclineCall(r.Context(), uid, r.PathValue("call_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

func (h *Handler) Cancel(w http.ResponseWriter, r *http.Request) {
	uid, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.CancelCall(r.Context(), uid, r.PathValue("call_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

func (h *Handler) Leave(w http.ResponseWriter, r *http.Request) {
	uid, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.LeaveCall(r.Context(), uid, r.PathValue("call_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

func (h *Handler) End(w http.ResponseWriter, r *http.Request) {
	uid, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.EndCall(r.Context(), uid, r.PathValue("call_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

func (h *Handler) Token(w http.ResponseWriter, r *http.Request) {
	uid, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.RefreshToken(r.Context(), uid, r.PathValue("call_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

func (h *Handler) MediaMode(w http.ResponseWriter, r *http.Request) {
	uid, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var body mediaModeBody
	if err := decodeJSON(r, &body); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	result, err := h.service.SetMediaMode(r.Context(), uid, r.PathValue("call_id"), body.MediaMode)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

func (h *Handler) Signal(w http.ResponseWriter, r *http.Request) {
	uid, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var body signalBody
	if err := decodeJSON(r, &body); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := h.service.Signal(r.Context(), service.SignalInput{
		ActorID: uid, CallID: r.PathValue("call_id"), Muted: body.Muted, Camera: body.Camera,
	}); err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *Handler) GetCall(w http.ResponseWriter, r *http.Request) {
	uid, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.GetCall(r.Context(), uid, r.PathValue("call_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

func (h *Handler) GetActive(w http.ResponseWriter, r *http.Request) {
	uid, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	result, err := h.service.GetActiveCall(r.Context(), uid)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if result == nil {
		utils.JSON(w, http.StatusOK, map[string]any{"call": nil, "livekit": nil})
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

func (h *Handler) ListHistory(w http.ResponseWriter, r *http.Request) {
	uid, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	q := r.URL.Query()
	result, err := h.service.ListHistory(r.Context(), uid, q.Get("filter"), q.Get("limit"), q.Get("offset"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

func (h *Handler) Webhook(w http.ResponseWriter, r *http.Request) {
	if err := h.service.HandleWebhook(r.Context(), r); err != nil {
		if errors.Is(err, service.ErrForbidden) || errors.Is(err, service.ErrLiveKitUnavailable) {
			utils.Error(w, http.StatusUnauthorized, "invalid webhook")
			return
		}
		utils.Error(w, http.StatusInternalServerError, "internal server error")
		return
	}
	w.WriteHeader(http.StatusOK)
}

func decodeJSON(r *http.Request, dst any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst)
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidInput), errors.Is(err, service.ErrSelfCall):
		utils.Error(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, service.ErrUserNotFound), errors.Is(err, service.ErrCallNotFound),
		errors.Is(err, service.ErrConversationNotFound):
		utils.Error(w, http.StatusNotFound, err.Error())
	case errors.Is(err, service.ErrNotFriends), errors.Is(err, service.ErrForbidden),
		errors.Is(err, service.ErrNotGroupMember):
		utils.Error(w, http.StatusForbidden, err.Error())
	case errors.Is(err, service.ErrConflict), errors.Is(err, service.ErrBusy):
		utils.Error(w, http.StatusConflict, err.Error())
	case errors.Is(err, service.ErrLiveKitUnavailable):
		utils.Error(w, http.StatusBadGateway, err.Error())
	default:
		utils.Error(w, http.StatusInternalServerError, "internal server error")
	}
}
