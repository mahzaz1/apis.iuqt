package notify

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"firebase.google.com/go/v4/messaging"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type mockMessenger struct {
	mu       sync.Mutex
	calls    int
	messages []*messaging.Message
	resp     *messaging.BatchResponse
	err      error
}

func (m *mockMessenger) SendEach(_ context.Context, messages []*messaging.Message) (*messaging.BatchResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	m.messages = append([]*messaging.Message(nil), messages...)
	if m.err != nil {
		return nil, m.err
	}
	if m.resp != nil {
		return m.resp, nil
	}
	responses := make([]*messaging.SendResponse, len(messages))
	for i := range messages {
		responses[i] = &messaging.SendResponse{Success: true, MessageID: "mid"}
	}
	return &messaging.BatchResponse{SuccessCount: len(messages), Responses: responses}, nil
}

type memTokens struct {
	mu     sync.Mutex
	tokens []deviceToken
}

func (m *memTokens) ListTokensByUsers(_ context.Context, userIDs []bson.ObjectID) ([]deviceToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	set := map[bson.ObjectID]struct{}{}
	for _, id := range userIDs {
		set[id] = struct{}{}
	}
	var out []deviceToken
	for _, t := range m.tokens {
		if _, ok := set[t.UserID]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}

func (m *memTokens) DeleteByToken(_ context.Context, token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := m.tokens[:0]
	for _, t := range m.tokens {
		if t.Token != token {
			kept = append(kept, t)
		}
	}
	m.tokens = kept
	return nil
}

func TestFirebasePushSendToUsers(t *testing.T) {
	uid := bson.NewObjectID()
	tokens := &memTokens{tokens: []deviceToken{{UserID: uid, Token: "tok-a"}, {UserID: uid, Token: "tok-b"}}}
	messenger := &mockMessenger{}
	sender := NewFirebasePushWithClient(messenger, tokens)

	err := sender.SendToUsers(context.Background(), []bson.ObjectID{uid}, PushPayload{
		Type: "incoming_call", CallID: "c1", MediaMode: "voice", CallType: "private",
		CallerID: "u1", CallerName: "Ada",
	})
	if err != nil {
		t.Fatalf("SendToUsers: %v", err)
	}
	if messenger.calls != 1 {
		t.Fatalf("expected 1 SendEach, got %d", messenger.calls)
	}
	if len(messenger.messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(messenger.messages))
	}
	if messenger.messages[0].Data["type"] != "incoming_call" {
		t.Fatalf("unexpected data: %#v", messenger.messages[0].Data)
	}
	if messenger.messages[0].Android == nil || messenger.messages[0].Android.Priority != "high" {
		t.Fatalf("expected high Android priority")
	}
}

func TestFirebasePushDropsUnregisteredToken(t *testing.T) {
	uid := bson.NewObjectID()
	tokens := &memTokens{tokens: []deviceToken{{UserID: uid, Token: "bad-tok"}, {UserID: uid, Token: "good-tok"}}}
	messenger := &mockMessenger{
		resp: &messaging.BatchResponse{
			FailureCount: 1,
			SuccessCount: 1,
			Responses: []*messaging.SendResponse{
				{Success: false, Error: errors.New("UNREGISTERED")},
				{Success: true, MessageID: "ok"},
			},
		},
	}
	sender := NewFirebasePushWithClient(messenger, tokens)
	sender.dropToken = func(err error) bool { return err != nil && err.Error() == "UNREGISTERED" }
	_ = sender.SendToUsers(context.Background(), []bson.ObjectID{uid}, PushPayload{Type: "incoming_call", CallID: "c1"})

	left, _ := tokens.ListTokensByUsers(context.Background(), []bson.ObjectID{uid})
	if len(left) != 1 || left[0].Token != "good-tok" {
		t.Fatalf("expected only good-tok remaining, got %#v", left)
	}
}

func TestFirebasePushSendEachErrorDoesNotFail(t *testing.T) {
	uid := bson.NewObjectID()
	tokens := &memTokens{tokens: []deviceToken{{UserID: uid, Token: "tok"}}}
	messenger := &mockMessenger{err: errors.New("network down")}
	sender := NewFirebasePushWithClient(messenger, tokens)
	if err := sender.SendToUsers(context.Background(), []bson.ObjectID{uid}, PushPayload{Type: "call_ended", CallID: "c1"}); err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
}

func TestNewPushSenderFallsBackWithoutCredentials(t *testing.T) {
	sender, querier, note, err := NewPushSender(JPushConfig{}, &memTokens{})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if _, ok := sender.(LoggingPush); !ok {
		t.Fatalf("expected LoggingPush, got %T (%s)", sender, note)
	}
	if querier != nil {
		t.Fatal("expected nil status querier without credentials")
	}
}

func TestNewPushSenderRequiredFailsWithoutCredentials(t *testing.T) {
	_, _, _, err := NewPushSender(JPushConfig{Required: true}, &memTokens{})
	if err == nil {
		t.Fatal("expected error when JPush required")
	}
}

func TestNewPushSenderUsesJPushWhenConfigured(t *testing.T) {
	sender, querier, note, err := NewPushSender(JPushConfig{
		AppKey:       "demo-app-key",
		MasterSecret: "demo-master-secret",
	}, &memTokens{})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if _, ok := sender.(*JPushPush); !ok {
		t.Fatalf("expected *JPushPush, got %T note=%s", sender, note)
	}
	if querier == nil {
		t.Fatal("expected status querier")
	}
}

func TestFCMConfigConfiguredRequiresBoth(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sa.json")
	_ = os.WriteFile(path, []byte(`{}`), 0o600)
	if (FCMConfig{CredentialsFile: path}).Configured() {
		t.Fatal("project id required")
	}
	if (FCMConfig{ProjectID: "x"}).Configured() {
		t.Fatal("credentials file required")
	}
	if !(FCMConfig{CredentialsFile: path, ProjectID: "x"}).Configured() {
		t.Fatal("expected configured")
	}
}
