package notify

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// CallbackEvidence is the verified-enough fields extracted from a JPush webhook.
type CallbackEvidence struct {
	MessageID       string
	UserID          string
	JPushMsgID      string
	RegistrationIDs []string
	// CallbackType is JPush callback type when present (1 = 送达回执).
	CallbackType int
	// Status is per-device delivery status when present (0 = 送达).
	Status *int
}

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
	ev := parseCallbackEvidence(raw)
	if ev.MessageID != "" || ev.JPushMsgID != "" {
		h.Tracker.ConfirmByCallback(r.Context(), ev)
	}
	w.WriteHeader(http.StatusNoContent)
}

func parseCallbackEvidence(raw []byte) CallbackEvidence {
	var root map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		return CallbackEvidence{}
	}

	var ev CallbackEvidence
	params := firstMap(root, "params")
	if params == nil {
		if cb := firstMap(root, "callback"); cb != nil {
			params = firstMap(cb, "params")
			if ev.CallbackType == 0 {
				ev.CallbackType = asInt(cb["type"])
			}
		}
	}
	if params != nil {
		ev.MessageID = asString(params["message_id"])
		ev.UserID = asString(params["user_id"])
		ev.JPushMsgID = firstNonEmpty(asString(params["msg_id"]), asString(params["jpush_msg_id"]))
		ev.RegistrationIDs = appendRegistrationIDs(ev.RegistrationIDs, params)
	}
	if ev.MessageID == "" {
		ev.MessageID = asString(root["message_id"])
	}
	if ev.UserID == "" {
		ev.UserID = asString(root["user_id"])
	}
	if ev.JPushMsgID == "" {
		ev.JPushMsgID = firstNonEmpty(asString(root["msg_id"]), asString(root["jpush_msg_id"]))
	}
	if ev.CallbackType == 0 {
		ev.CallbackType = asInt(root["type"])
	}
	if st, ok := asIntPtr(root["status"]); ok {
		ev.Status = st
	} else if params != nil {
		if st, ok := asIntPtr(params["status"]); ok {
			ev.Status = st
		}
	}
	ev.RegistrationIDs = appendRegistrationIDs(ev.RegistrationIDs, root)
	ev.RegistrationIDs = uniqueNonEmpty(ev.RegistrationIDs)
	return ev
}

// extractCallbackIDs kept for older tests / callers.
func extractCallbackIDs(raw []byte) (messageID, userID, jpushMsgID string) {
	ev := parseCallbackEvidence(raw)
	return ev.MessageID, ev.UserID, ev.JPushMsgID
}

func firstMap(root map[string]any, key string) map[string]any {
	if root == nil {
		return nil
	}
	m, _ := root[key].(map[string]any)
	return m
}

func appendRegistrationIDs(dst []string, m map[string]any) []string {
	if m == nil {
		return dst
	}
	if id := asString(m["registration_id"]); id != "" {
		dst = append(dst, id)
	}
	if id := asString(m["registrationId"]); id != "" {
		dst = append(dst, id)
	}
	switch v := m["registration_ids"].(type) {
	case []any:
		for _, item := range v {
			if id := asString(item); id != "" {
				dst = append(dst, id)
			}
		}
	case []string:
		dst = append(dst, v...)
	}
	return dst
}

func uniqueNonEmpty(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func asString(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case json.Number:
		return strings.TrimSpace(t.String())
	case float64:
		return strings.TrimSpace(jpushMsgIDString(t))
	default:
		return strings.TrimSpace(jpushMsgIDString(t))
	}
}

func asInt(v any) int {
	if p, ok := asIntPtr(v); ok && p != nil {
		return *p
	}
	return 0
}

func asIntPtr(v any) (*int, bool) {
	switch t := v.(type) {
	case nil:
		return nil, false
	case int:
		return &t, true
	case int64:
		n := int(t)
		return &n, true
	case float64:
		n := int(t)
		return &n, true
	case json.Number:
		i, err := t.Int64()
		if err != nil {
			return nil, false
		}
		n := int(i)
		return &n, true
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return nil, false
		}
		i, err := strconv.Atoi(s)
		if err != nil {
			return nil, false
		}
		return &i, true
	default:
		return nil, false
	}
}
