package notify

import (
    "context"
    "encoding/json"
    "fmt"
    "log"
    "os"
    "strings"
    "time"

    firebase "firebase.google.com/go/v4"
    "firebase.google.com/go/v4/messaging"
    "go.mongodb.org/mongo-driver/v2/bson"
    "google.golang.org/api/option"
)

// Android notification channels (Flutter must create matching channels).
const (
    androidChannelMessages = "iuqt_messages"
    androidChannelCalls    = "iuqt_calls"
    androidChannelSocial   = "iuqt_social"

    fcmSendMaxAttempts = 3
)

// fcmMessenger is the subset of messaging.Client used for delivery.
type fcmMessenger interface {
    SendEach(ctx context.Context, messages []*messaging.Message) (*messaging.BatchResponse, error)
}

// FirebasePush sends FCM via the Firebase Admin SDK.
// Successful FCM send never upgrades chat delivery ticks — only authenticated client ACK does.
//
// new_message strategy:
//   - Android: data-only + high priority. A notification block is drawn by the
//     system and Android does not start the app, so a killed process could
//     never POST /delivered. The data message starts the background isolate,
//     which shows the iuqt_messages alert and acknowledges delivery. FCM
//     accepting the send is not device delivery and must not change ticks.
//   - iOS: notification + data so APNs can show the tray when killed.
// Calls and social keep notification + data on both platforms.
type FirebasePush struct {
    client    fcmMessenger
    tokens    DeviceTokenSource
    dropToken func(error) bool
}

// NewFirebasePush initializes the Firebase Admin app and messaging client.
func NewFirebasePush(ctx context.Context, cfg FCMConfig, tokens DeviceTokenSource) (*FirebasePush, error) {
    cfg = cfg.WithResolvedPath()
    if !cfg.Configured() {
        return nil, fmt.Errorf("FCM credentials file and project id are required")
    }
    if err := validateServiceAccountProject(cfg.CredentialsFile, cfg.ProjectID); err != nil {
        return nil, err
    }
    app, err := firebase.NewApp(ctx, &firebase.Config{ProjectID: cfg.ProjectID}, option.WithCredentialsFile(cfg.CredentialsFile))
    if err != nil {
        return nil, fmt.Errorf("firebase app: %w", err)
    }
    client, err := app.Messaging(ctx)
    if err != nil {
        return nil, fmt.Errorf("firebase messaging: %w", err)
    }
    return NewFirebasePushWithClient(client, tokens), nil
}

func validateServiceAccountProject(credentialsFile, projectID string) error {
    raw, err := os.ReadFile(credentialsFile)
    if err != nil {
        return fmt.Errorf("read FCM credentials: %w", err)
    }
    var sa struct {
        Type      string `json:"type"`
        ProjectID string `json:"project_id"`
    }
    if err := json.Unmarshal(raw, &sa); err != nil {
        return fmt.Errorf("parse FCM credentials JSON: %w", err)
    }
    if strings.TrimSpace(sa.Type) != "" && sa.Type != "service_account" {
        return fmt.Errorf("FCM credentials type must be service_account, got %q", sa.Type)
    }
    if sa.ProjectID == "" {
        return fmt.Errorf("FCM credentials missing project_id")
    }
    if sa.ProjectID != strings.TrimSpace(projectID) {
        return fmt.Errorf("FCM_PROJECT_ID %q does not match credentials project_id %q", projectID, sa.ProjectID)
    }
    return nil
}

// NewFirebasePushWithClient builds a sender around an injected messaging client (tests).
func NewFirebasePushWithClient(client fcmMessenger, tokens DeviceTokenSource) *FirebasePush {
    return &FirebasePush{client: client, tokens: tokens, dropToken: shouldDropToken}
}

// SendToUsers delivers high-priority pushes to all registered devices for the given users.
// Invalid/expired tokens are deleted best-effort. Failures are logged and do not fail callers.
func (p *FirebasePush) SendToUsers(ctx context.Context, userIDs []bson.ObjectID, payload PushPayload) error {
    if p == nil || p.client == nil || len(userIDs) == 0 {
        return nil
    }
    if p.tokens == nil {
        return nil
    }
    items, err := p.tokens.ListTokensByUsers(ctx, userIDs)
    if err != nil {
        log.Printf("fcm list tokens failed: %v", err)
        return nil
    }
    if len(items) == 0 {
        return nil
    }

    title, body := AlertTitleBody(payload)
    data := payloadToData(payload)
    data["title"] = title
    data["body"] = body
    data["android_channel_id"] = androidChannelFor(payload.Type)
    if payload.Type == TypeNewMessage {
        data["ack_required"] = "true"
    }

    messages := make([]*messaging.Message, 0, len(items))
    for _, item := range items {
        if strings.TrimSpace(item.Token) == "" {
            continue
        }
        platform := strings.ToLower(strings.TrimSpace(item.Platform))
        if platform != "android" && platform != "ios" {
            log.Printf("fcm skip token: unsupported or empty platform=%q", platform)
            continue
        }
        messages = append(messages, buildFCMMessage(item, payload, data, title, body))
    }
    if len(messages) == 0 {
        return nil
    }

    const batchSize = 500
    var lastErr error
    anySuccess := false
    for start := 0; start < len(messages); start += batchSize {
        end := start + batchSize
        if end > len(messages) {
            end = len(messages)
        }
        batch := messages[start:end]
        br, err := sendEachWithRetry(ctx, p.client, batch)
        if err != nil {
            log.Printf("fcm SendEach failed after retries: %v", err)
            lastErr = err
            continue
        }
        if br == nil {
            continue
        }
        for i, resp := range br.Responses {
            if resp.Success {
                anySuccess = true
                continue
            }
            token := batch[i].Token
            drop := p.dropToken
            if drop == nil {
                drop = shouldDropToken
            }
            if resp.Error != nil && drop(resp.Error) {
                if delErr := p.tokens.DeleteByToken(ctx, token); delErr != nil {
                    log.Printf("fcm delete invalid token failed: %v", delErr)
                } else {
                    log.Printf("fcm removed invalid token after send error: %v", resp.Error)
                }
                continue
            }
            if resp.Error != nil {
                lastErr = resp.Error
                log.Printf("fcm send failed for token: %v", resp.Error)
            }
        }
    }
    // Surface total failure so the durable chat queue can retry with backoff.
    // Partial success (any device) is treated as delivered for aggregation purposes.
    if !anySuccess && lastErr != nil {
        return lastErr
    }
    return nil
}

func sendEachWithRetry(ctx context.Context, client fcmMessenger, batch []*messaging.Message) (*messaging.BatchResponse, error) {
    var last error
    for attempt := 1; attempt <= fcmSendMaxAttempts; attempt++ {
        if err := ctx.Err(); err != nil {
            return nil, err
        }
        br, err := client.SendEach(ctx, batch)
        if err == nil {
            return br, nil
        }
        last = err
        if attempt == fcmSendMaxAttempts || !isRetryableSendError(err) {
            break
        }
        backoff := time.Duration(attempt) * 250 * time.Millisecond
        log.Printf("fcm SendEach retry %d/%d after %v: %v", attempt, fcmSendMaxAttempts, backoff, err)
        select {
        case <-ctx.Done():
            return nil, ctx.Err()
        case <-time.After(backoff):
        }
    }
    return nil, last
}

func isRetryableSendError(err error) bool {
    if err == nil {
        return false
    }
    if messaging.IsInternal(err) ||
        messaging.IsUnavailable(err) ||
        messaging.IsServerUnavailable(err) ||
        messaging.IsQuotaExceeded(err) ||
        messaging.IsMessageRateExceeded(err) {
        return true
    }
    // Network / transport failures are not always typed as messaging errors.
    msg := strings.ToLower(err.Error())
    return strings.Contains(msg, "timeout") ||
        strings.Contains(msg, "connection") ||
        strings.Contains(msg, "temporary") ||
        strings.Contains(msg, "unavailable") ||
        strings.Contains(msg, "reset")
}

func buildFCMMessage(item deviceToken, payload PushPayload, data map[string]string, title, body string) *messaging.Message {
    msgData := copyStringMap(data)

    msg := &messaging.Message{
        Token: item.Token,
        Data:  msgData,
    }

    // Android chat must stay data-only so a killed app is started and can ACK.
    // Calls and social keep the notification block below.
    if payload.Type == TypeNewMessage && strings.EqualFold(strings.TrimSpace(item.Platform), "android") {
        ttl := 24 * time.Hour
        msg.Android = &messaging.AndroidConfig{
            Priority:    "high",
            TTL:         &ttl,
            CollapseKey: collapseTag(payload),
        }
        return msg
    }

    msg.Notification = &messaging.Notification{Title: title, Body: body}
    msg.Android = buildAndroidNotificationConfig(payload, title, body)
    msg.APNS = buildAPNSAlertConfig(payload, title, body)
    return msg
}

func buildAndroidNotificationConfig(payload PushPayload, title, body string) *messaging.AndroidConfig {
    ttl := 24 * time.Hour
    tag := collapseTag(payload)
    return &messaging.AndroidConfig{
        Priority:    "high",
        TTL:         &ttl,
        CollapseKey: tag,
        Notification: &messaging.AndroidNotification{
            Title:        title,
            Body:         body,
            ChannelID:    androidChannelFor(payload.Type),
            Priority:     messaging.PriorityHigh,
            DefaultSound: true,
            Sound:        "default",
            Tag:          tag,
        },
    }
}

func buildAPNSAlertConfig(payload PushPayload, title, body string) *messaging.APNSConfig {
    badge := 1
    tag := collapseTag(payload)
    if len(tag) > 64 {
        tag = tag[:64]
    }
    headers := map[string]string{
        "apns-priority":  "10",
        "apns-push-type": "alert",
    }
    if tag != "" {
        headers["apns-collapse-id"] = tag
    }
    return &messaging.APNSConfig{
        Headers: headers,
        Payload: &messaging.APNSPayload{
            Aps: &messaging.Aps{
                Alert: &messaging.ApsAlert{
                    Title: title,
                    Body:  body,
                },
                Sound:            "default",
                Badge:            &badge,
                ContentAvailable: true,
                MutableContent:   true,
                Category:         apnsCategory(payload.Type),
                ThreadID:         tag,
            },
        },
    }
}

func copyStringMap(in map[string]string) map[string]string {
    out := make(map[string]string, len(in))
    for k, v := range in {
        out[k] = v
    }
    return out
}

func androidChannelFor(pushType string) string {
    switch pushType {
    case TypeIncomingCall, TypeCallCancelled, TypeCallEnded, TypeCallMissed:
        return androidChannelCalls
    case TypeFriendRequest, TypeFriendAccepted, TypeGroupAdded, TypeGroupRemoved, TypeSessionReplaced:
        return androidChannelSocial
    default:
        return androidChannelMessages
    }
}

func apnsCategory(pushType string) string {
    switch pushType {
    case TypeIncomingCall:
        return "INCOMING_CALL"
    case TypeNewMessage:
        return "NEW_MESSAGE"
    default:
        return "GENERAL"
    }
}

func collapseTag(payload PushPayload) string {
    switch {
    case strings.TrimSpace(payload.CallID) != "":
        return "call:" + strings.TrimSpace(payload.CallID)
    case strings.TrimSpace(payload.ConversationID) != "":
        return "chat:" + strings.TrimSpace(payload.ConversationID)
    case strings.TrimSpace(payload.RequestID) != "":
        return "friend:" + strings.TrimSpace(payload.RequestID)
    default:
        return strings.TrimSpace(payload.Type)
    }
}

func shouldDropToken(err error) bool {
    return messaging.IsUnregistered(err) ||
        messaging.IsRegistrationTokenNotRegistered(err) ||
        messaging.IsInvalidArgument(err) ||
        messaging.IsSenderIDMismatch(err)
}