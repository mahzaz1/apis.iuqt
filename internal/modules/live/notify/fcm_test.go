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
    tokens := &memTokens{tokens: []deviceToken{
        {UserID: uid, Token: "tok-a", Platform: "android"},
        {UserID: uid, Token: "tok-b", Platform: "ios"},
    }}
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
    msg := messenger.messages[0]
    if msg.Data["type"] != "incoming_call" {
        t.Fatalf("unexpected data: %#v", msg.Data)
    }
    if msg.Notification == nil || msg.Notification.Title == "" || msg.Notification.Body == "" {
        t.Fatalf("expected notification title/body, got %#v", msg.Notification)
    }
    if msg.Android == nil || msg.Android.Priority != "high" {
        t.Fatalf("expected high Android priority")
    }
    if msg.Android.Notification == nil || msg.Android.Notification.ChannelID != androidChannelCalls {
        t.Fatalf("expected calls channel, got %#v", msg.Android.Notification)
    }
    if msg.APNS == nil || msg.APNS.Payload == nil || msg.APNS.Payload.Aps == nil || msg.APNS.Payload.Aps.Alert == nil {
        t.Fatalf("expected APNS alert payload")
    }
}

func TestFirebasePushNewMessageAndroidShowsAlert(t *testing.T) {
    uid := bson.NewObjectID()
    tokens := &memTokens{tokens: []deviceToken{{UserID: uid, Token: "tok", Platform: "android"}}}
    messenger := &mockMessenger{}
    sender := NewFirebasePushWithClient(messenger, tokens)
    _ = sender.SendToUsers(context.Background(), []bson.ObjectID{uid}, PushPayload{
        Type: TypeNewMessage, ConversationID: "c1", MessageID: "m1", Preview: "hi", SenderName: "Bob",
    })
    if len(messenger.messages) != 1 {
        t.Fatalf("expected 1 message")
    }
    msg := messenger.messages[0]
    if msg.Notification == nil || msg.Notification.Title != "Bob" || msg.Notification.Body != "hi" {
        t.Fatalf("android new_message must include a notification, got %#v", msg.Notification)
    }
    if msg.Android == nil || msg.Android.Priority != "high" || msg.Android.Notification == nil {
        t.Fatalf("expected high-priority android notification, got %#v", msg.Android)
    }
    if msg.Android.Notification.ChannelID != androidChannelMessages {
        t.Fatalf("channel=%q", msg.Android.Notification.ChannelID)
    }
    if msg.Android.CollapseKey != "chat:c1" || msg.Android.Notification.Tag != "chat:c1" {
        t.Fatalf("collapse=%q tag=%q", msg.Android.CollapseKey, msg.Android.Notification.Tag)
    }
    if msg.Data["ack_required"] != "true" || msg.Data["title"] != "Bob" || msg.Data["body"] != "hi" {
        t.Fatalf("unexpected data %#v", msg.Data)
    }
    if msg.Data["android_channel_id"] != androidChannelMessages {
        t.Fatalf("channel=%q", msg.Data["android_channel_id"])
    }
}

func TestFirebasePushNewMessageIOSKeepsAlert(t *testing.T) {
    uid := bson.NewObjectID()
    tokens := &memTokens{tokens: []deviceToken{{UserID: uid, Token: "tok", Platform: "ios"}}}
    messenger := &mockMessenger{}
    sender := NewFirebasePushWithClient(messenger, tokens)
    _ = sender.SendToUsers(context.Background(), []bson.ObjectID{uid}, PushPayload{
        Type: TypeNewMessage, ConversationID: "c1", MessageID: "m1", Preview: "hi", SenderName: "Bob",
    })
    msg := messenger.messages[0]
    if msg.Notification == nil || msg.Notification.Title != "Bob" {
        t.Fatalf("ios new_message needs alert notification, got %#v", msg.Notification)
    }
    if msg.APNS == nil || msg.APNS.Payload.Aps.Alert == nil {
        t.Fatal("expected APNS alert")
    }
    if msg.APNS.Headers["apns-collapse-id"] != "chat:c1" {
        t.Fatalf("apns-collapse-id=%q", msg.APNS.Headers["apns-collapse-id"])
    }
    if msg.APNS.Payload.Aps.ThreadID != "chat:c1" {
        t.Fatalf("thread-id=%q", msg.APNS.Payload.Aps.ThreadID)
    }
}

func TestFirebasePushSkipsEmptyOrUnknownPlatform(t *testing.T) {
    uid := bson.NewObjectID()
    tokens := &memTokens{tokens: []deviceToken{
        {UserID: uid, Token: "tok-empty", Platform: ""},
        {UserID: uid, Token: "tok-web", Platform: "web"},
    }}
    messenger := &mockMessenger{}
    sender := NewFirebasePushWithClient(messenger, tokens)
    _ = sender.SendToUsers(context.Background(), []bson.ObjectID{uid}, PushPayload{
        Type: TypeNewMessage, ConversationID: "c1", MessageID: "m1", Preview: "hi", SenderName: "Bob",
    })
    if messenger.calls != 0 || len(messenger.messages) != 0 {
        t.Fatalf("empty/unknown platforms must be skipped, calls=%d msgs=%d", messenger.calls, len(messenger.messages))
    }
}

func TestFirebasePushSendEachRetriesThenSucceeds(t *testing.T) {
    uid := bson.NewObjectID()
    tokens := &memTokens{tokens: []deviceToken{{UserID: uid, Token: "tok", Platform: "android"}}}
    messenger := &flakyMessenger{failTimes: 2}
    sender := NewFirebasePushWithClient(messenger, tokens)
    if err := sender.SendToUsers(context.Background(), []bson.ObjectID{uid}, PushPayload{
        Type: TypeNewMessage, ConversationID: "c1", MessageID: "m1", Preview: "hi",
    }); err != nil {
        t.Fatalf("unexpected err: %v", err)
    }
    if messenger.calls != 3 {
        t.Fatalf("expected 3 attempts, got %d", messenger.calls)
    }
}

type flakyMessenger struct {
    calls     int
    failTimes int
}

func (m *flakyMessenger) SendEach(_ context.Context, messages []*messaging.Message) (*messaging.BatchResponse, error) {
    m.calls++
    if m.calls <= m.failTimes {
        return nil, errors.New("temporary unavailable")
    }
    responses := make([]*messaging.SendResponse, len(messages))
    for i := range messages {
        responses[i] = &messaging.SendResponse{Success: true, MessageID: "ok"}
    }
    return &messaging.BatchResponse{SuccessCount: len(messages), Responses: responses}, nil
}

func TestFirebasePushDropsUnregisteredToken(t *testing.T) {
    uid := bson.NewObjectID()
    tokens := &memTokens{tokens: []deviceToken{
        {UserID: uid, Token: "bad-tok", Platform: "android"},
        {UserID: uid, Token: "good-tok", Platform: "android"},
    }}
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

func TestFirebasePushSendEachTotalFailureReturnsError(t *testing.T) {
    uid := bson.NewObjectID()
    tokens := &memTokens{tokens: []deviceToken{{UserID: uid, Token: "tok", Platform: "android"}}}
    messenger := &mockMessenger{err: errors.New("network down")}
    sender := NewFirebasePushWithClient(messenger, tokens)
    // Total failure must surface so the durable chat queue can retry with backoff.
    // Async callers still ignore the error.
    if err := sender.SendToUsers(context.Background(), []bson.ObjectID{uid}, PushPayload{Type: "call_ended", CallID: "c1"}); err == nil {
        t.Fatal("expected error when all FCM sends fail")
    }
}

func TestNewPushSenderUsesLoggingWithoutProvider(t *testing.T) {
    sender, note, err := NewPushSender(context.Background(), FCMConfig{}, &memTokens{})
    if err != nil {
        t.Fatalf("unexpected err: %v", err)
    }
    if _, ok := sender.(LoggingPush); !ok {
        t.Fatalf("expected LoggingPush, got %T (%s)", sender, note)
    }
}

func TestNewPushSenderRequiredFailsWithoutCredentials(t *testing.T) {
    _, note, err := NewPushSender(context.Background(), FCMConfig{Required: true}, &memTokens{})
    if err == nil {
        t.Fatalf("expected error when FCM required, note=%s", note)
    }
}

func TestNewPushSenderRequiredFailsWhenFileMissing(t *testing.T) {
    _, _, err := NewPushSender(context.Background(), FCMConfig{
        Required: true, ProjectID: "iuqt-chat", CredentialsFile: "/tmp/iuqt-missing-fcm-sa.json",
    }, &memTokens{})
    if err == nil {
        t.Fatal("expected error when credentials file missing and Required")
    }
}

func TestNewPushSenderNoopWithoutTokens(t *testing.T) {
    sender, note, err := NewPushSender(context.Background(), FCMConfig{}, nil)
    if err != nil {
        t.Fatalf("unexpected err: %v", err)
    }
    if _, ok := sender.(NoopPush); !ok {
        t.Fatalf("expected NoopPush, got %T (%s)", sender, note)
    }
}

func TestNewPushSenderUsesFirebaseWhenConfigured(t *testing.T) {
    cred := filepath.Join("..", "..", "..", "..", "iuqt-chat-firebase-adminsdk-fbsvc-410406e761.json")
    if _, err := os.Stat(cred); err != nil {
        t.Skip("service account JSON not present in repo root")
    }
    sender, note, err := NewPushSender(context.Background(), FCMConfig{
        ProjectID: "iuqt-chat", CredentialsFile: cred,
    }, &memTokens{})
    if err != nil {
        t.Fatalf("unexpected err: %v (%s)", err, note)
    }
    if _, ok := sender.(*FirebasePush); !ok {
        t.Fatalf("expected *FirebasePush, got %T (%s)", sender, note)
    }
}

func TestNewPushSenderFallsBackWhenCredentialsMissingOnDisk(t *testing.T) {
    sender, note, err := NewPushSender(context.Background(), FCMConfig{
        ProjectID: "iuqt-chat", CredentialsFile: "/tmp/iuqt-missing-fcm-sa.json",
    }, &memTokens{})
    if err != nil {
        t.Fatalf("unexpected err: %v", err)
    }
    if _, ok := sender.(LoggingPush); !ok {
        t.Fatalf("expected LoggingPush fallback, got %T (%s)", sender, note)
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