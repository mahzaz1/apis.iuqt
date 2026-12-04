package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"apis.iuqt/internal/middleware"
	"apis.iuqt/internal/modules/auth/token"
	"apis.iuqt/internal/modules/devices/service"
	"apis.iuqt/pkg/utils"
)

// Handler holds device token HTTP handlers.
type Handler struct {
	service *service.Service
	tokens  *token.Manager
}

// New creates a devices handler.
func New(svc *service.Service, tokens *token.Manager) *Handler {
	return &Handler{service: svc, tokens: tokens}
}

type registerBody struct {
	DeviceID string `json:"device_id"`
	Token    string `json:"token"`
	Platform string `json:"platform"`
}

// RegisterRoutes mounts device routes.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/devices", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.Register)))
	mux.Handle("GET /api/v1/devices", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.List)))
	mux.Handle("DELETE /api/v1/devices/{device_id}", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.Unregister)))
}

func (h *Handler) Register(w http.ResponseWriter, r *http.Request) {
	uid, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var body registerBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	result, err := h.service.Register(r.Context(), service.RegisterInput{
		UserID: uid, DeviceID: body.DeviceID, Token: body.Token, Platform: body.Platform,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, result)
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	uid, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	items, err := h.service.List(r.Context(), uid)
	if err != nil {
		writeErr(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) Unregister(w http.ResponseWriter, r *http.Request) {
	uid, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if err := h.service.Unregister(r.Context(), uid, r.PathValue("device_id")); err != nil {
		writeErr(w, err)
		return
	}
	utils.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func writeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidInput):
		utils.Error(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, service.ErrNotFound):
		utils.Error(w, http.StatusNotFound, err.Error())
	default:
		utils.Error(w, http.StatusInternalServerError, "internal server error")
	}
}
