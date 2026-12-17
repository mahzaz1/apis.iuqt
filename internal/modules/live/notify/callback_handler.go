package notify

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// CallbackHandler receives JPush 送达回执 webhooks.
type CallbackHandler struct {
	Tracker *DeliveryTracker
	AppKey  string
	Secret  string
}

// RegisterRoutes mounts the unauthenticated JPush callback (secured by Basic Auth).
func (h *CallbackHandler) RegisterRoutes(mux *http.ServeMux) {
	if h == nil || mux == nil {
		return
	}
	mux.HandleFunc("POST /api/v1/jpush/callback", h.ServeHTTP)
}

func (h *CallbackHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.Tracker == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if user, pass, ok := r.BasicAuth(); !ok ||
		strings.TrimSpace(user) != strings.TrimSpace(h.AppKey) ||
		strings.TrimSpace(pass) != strings.TrimSpace(h.Secret) {
		// Some JPush setups call without Basic Auth; still accept if params present,
		// but prefer rejecting when credentials are configured.
		if strings.TrimSpace(h.AppKey) != "" && strings.TrimSpace(h.Secret) != "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	messageID, userID, jpushMsgID := extractCallbackIDs(raw)
	if messageID != "" {
		h.Tracker.ConfirmByCallback(r.Context(), messageID, userID, jpushMsgID)
	}
	w.WriteHeader(http.StatusNoContent)
}

func extractCallbackIDs(raw []byte) (messageID, userID, jpushMsgID string) {
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return "", "", ""
	}
	// Common shapes: {params:{...}}, {callback:{params:{...}}}, flat extras.
	if params, ok := root["params"].(map[string]any); ok {
		messageID = asString(params["message_id"])
		userID = asString(params["user_id"])
		jpushMsgID = asString(params["msg_id"])
		if jpushMsgID == "" {
			jpushMsgID = asString(params["jpush_msg_id"])
		}
	}
	if messageID == "" {
		if cb, ok := root["callback"].(map[string]any); ok {
			if params, ok := cb["params"].(map[string]any); ok {
				messageID = asString(params["message_id"])
				userID = asString(params["user_id"])
				jpushMsgID = asString(params["msg_id"])
				if jpushMsgID == "" {
					jpushMsgID = asString(params["jpush_msg_id"])
				}
			}
		}
	}
	if messageID == "" {
		messageID = asString(root["message_id"])
		userID = asString(root["user_id"])
	}
	if jpushMsgID == "" {
		jpushMsgID = asString(root["msg_id"])
	}
	return messageID, userID, jpushMsgID
}

func asString(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64:
		return strings.TrimSpace(jpushMsgIDString(t))
	default:
		return strings.TrimSpace(jpushMsgIDString(t))
	}
}
