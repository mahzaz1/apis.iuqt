package ops

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"apis.iuqt/internal/modules/live/notify"
	"apis.iuqt/pkg/utils"
)

// Handler exposes safe operational endpoints (no message content / credentials).
type Handler struct {
	queue *notify.ChatNotifyQueue
	token string
}

// New creates an ops handler. If token is empty, protected routes return 404.
func New(queue *notify.ChatNotifyQueue, healthToken string) *Handler {
	return &Handler{queue: queue, token: strings.TrimSpace(healthToken)}
}

// RegisterRoutes mounts ops routes.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	if h == nil || mux == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/ops/push-notify-health", h.PushNotifyHealth)
}

// PushNotifyHealth returns durable chat notification queue health.
// Auth: header X-Ops-Token must match OPS_HEALTH_TOKEN. Disabled when token unset.
func (h *Handler) PushNotifyHealth(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.token == "" {
		http.NotFound(w, r)
		return
	}
	got := strings.TrimSpace(r.Header.Get("X-Ops-Token"))
	if subtle.ConstantTimeCompare([]byte(got), []byte(h.token)) != 1 {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if h.queue == nil {
		utils.JSON(w, http.StatusOK, map[string]any{
			"status":  "disabled",
			"message": "chat notify queue not configured",
		})
		return
	}
	snap := h.queue.Health(r.Context())
	utils.JSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"queue":  snap,
	})
}
