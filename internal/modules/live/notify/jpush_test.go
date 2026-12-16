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
		_, _ = w.Write([]byte(`{"msg_id":"1828256757"}`))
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
	opts, _ := gotBody["options"].(map[string]any)
	if opts["apns_production"] != false {
		t.Fatalf("default apns_production want false, got %v", opts["apns_production"])
	}
	android, _ := gotBody["notification"].(map[string]any)["android"].(map[string]any)
	if android["priority"] != float64(2) {
		t.Fatalf("android priority=%v", android["priority"])
	}
}

func TestJPushQueryRegistrationDelivery(t *testing.T) {
	t.Parallel()
	uid := bson.NewObjectID()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v3/status/message" {
			t.Fatalf("path=%s", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"reg-1":{"status":0},"reg-2":{"status":1}}`))
	}))
	t.Cleanup(srv.Close)

	sender, err := NewJPushPush(JPushConfig{
		AppKey: "a", MasterSecret: "s",
		ReportBase: srv.URL, HTTPClient: srv.Client(),
	}, &memTokens{tokens: []deviceToken{{UserID: uid, Token: "reg-1"}}})
	if err != nil {
		t.Fatal(err)
	}
	ok, err := sender.QueryRegistrationDelivery(context.Background(), "99", []string{"reg-1", "reg-2"})
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
}

func TestJPushAPNsProductionOption(t *testing.T) {
	t.Parallel()

	uid := bson.NewObjectID()
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)

	sender, err := NewJPushPush(JPushConfig{
		AppKey: "a", MasterSecret: "s", APNsProduction: true,
		APIBase: srv.URL, HTTPClient: srv.Client(),
	}, &memTokens{tokens: []deviceToken{{UserID: uid, Token: "r1"}}})
	if err != nil {
		t.Fatal(err)
	}
	_ = sender.SendToUsers(context.Background(), []bson.ObjectID{uid}, PushPayload{Type: "new_message"})
	opts, _ := gotBody["options"].(map[string]any)
	if opts["apns_production"] != true {
		t.Fatalf("want apns_production true, got %v", opts["apns_production"])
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
