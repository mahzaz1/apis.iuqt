package ops

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"apis.iuqt/internal/modules/live/notify"
)

func TestPushNotifyHealthAuthAndPayload(t *testing.T) {
	store := notify.NewMemoryPendingStore()
	q := notify.NewChatNotifyQueue(store, notify.NoopPush{}, nil, nil, notify.ChatQueueConfig{
		Debounce:     time.Second,
		PollInterval: time.Millisecond,
		WorkerID:     "ops-test",
	})
	h := New(q, "secret-token")

	req := httptest.NewRequest(http.MethodGet, "/api/v1/ops/push-notify-health", nil)
	rec := httptest.NewRecorder()
	h.PushNotifyHealth(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d want 401", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/ops/push-notify-health", nil)
	req.Header.Set("X-Ops-Token", "secret-token")
	rec = httptest.NewRecorder()
	h.PushNotifyHealth(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json: %v", err)
	}
	if body["status"] != "ok" {
		t.Fatalf("body=%v", body)
	}
	queue, _ := body["queue"].(map[string]any)
	if queue["worker_id"] != "ops-test" {
		t.Fatalf("queue=%v", queue)
	}
}

func TestPushNotifyHealthDisabledWithoutToken(t *testing.T) {
	h := New(nil, "")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/ops/push-notify-health", nil)
	rec := httptest.NewRecorder()
	h.PushNotifyHealth(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status=%d want 404", rec.Code)
	}
}
