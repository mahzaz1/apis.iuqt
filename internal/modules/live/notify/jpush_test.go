package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestJPushPushSendsRegistrationIDs(t *testing.T) {
	t.Parallel()

	uid := bson.NewObjectID()
	var gotBody map[string]any
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"msg_id":"1"}`))
	}))
	t.Cleanup(srv.Close)

	tokens := &memTokens{tokens: []deviceToken{{UserID: uid, Token: "reg-id-1"}}}
	sender, err := NewJPushPush(JPushConfig{
		AppKey:       "appkey",
		MasterSecret: "secret",
		APIBase:      srv.URL,
		HTTPClient:   srv.Client(),
	}, tokens)
	if err != nil {
		t.Fatalf("NewJPushPush: %v", err)
	}
	if err := sender.SendToUsers(context.Background(), []bson.ObjectID{uid}, PushPayload{
		Type:       "incoming_call",
		CallID:     "c1",
		CallerName: "Ali",
	}); err != nil {
		t.Fatalf("SendToUsers: %v", err)
	}
	if gotAuth == "" || !stringsHasPrefix(gotAuth, "Basic ") {
		t.Fatalf("expected Basic auth, got %q", gotAuth)
	}
	aud, _ := gotBody["audience"].(map[string]any)
	ids, _ := aud["registration_id"].([]any)
	if len(ids) != 1 || ids[0] != "reg-id-1" {
		t.Fatalf("audience=%v", aud)
	}
}

func stringsHasPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}

func TestJPushConfigConfigured(t *testing.T) {
	t.Parallel()
	if (JPushConfig{AppKey: "a"}).Configured() {
		t.Fatal("master secret required")
	}
	if (JPushConfig{MasterSecret: "s"}).Configured() {
		t.Fatal("app key required")
	}
	if !(JPushConfig{AppKey: "a", MasterSecret: "s"}).Configured() {
		t.Fatal("expected configured")
	}
}
