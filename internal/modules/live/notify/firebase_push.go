package notify

import (
	"context"
	"fmt"
	"log"

	firebase "firebase.google.com/go/v4"
	"firebase.google.com/go/v4/messaging"
	"go.mongodb.org/mongo-driver/v2/bson"
	"google.golang.org/api/option"
)

// fcmMessenger is the subset of messaging.Client used for delivery.
type fcmMessenger interface {
	SendEach(ctx context.Context, messages []*messaging.Message) (*messaging.BatchResponse, error)
}

// FirebasePush sends data-only FCM notifications via the Firebase Admin SDK.
type FirebasePush struct {
	client    fcmMessenger
	tokens    DeviceTokenSource
	dropToken func(error) bool
}

// NewFirebasePush initializes the Firebase Admin app and messaging client.
func NewFirebasePush(ctx context.Context, cfg FCMConfig, tokens DeviceTokenSource) (*FirebasePush, error) {
	if !cfg.Configured() {
		return nil, fmt.Errorf("FCM credentials file and project id are required")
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

// NewFirebasePushWithClient builds a sender around an injected messaging client (tests).
func NewFirebasePushWithClient(client fcmMessenger, tokens DeviceTokenSource) *FirebasePush {
	return &FirebasePush{client: client, tokens: tokens, dropToken: shouldDropToken}
}

// SendToUsers delivers a data-only high-priority push to all registered devices
// for the given users. Invalid/expired tokens are deleted best-effort.
// Delivery failures are logged and do not fail the call lifecycle.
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

	data := payloadToData(payload)
	messages := make([]*messaging.Message, 0, len(items))
	for _, item := range items {
		if item.Token == "" {
			continue
		}
		messages = append(messages, &messaging.Message{
			Token: item.Token,
			Data:  data,
			Android: &messaging.AndroidConfig{
				Priority: "high",
			},
			APNS: &messaging.APNSConfig{
				Headers: map[string]string{"apns-priority": "10"},
				Payload: &messaging.APNSPayload{
					Aps: &messaging.Aps{ContentAvailable: true},
				},
			},
		})
	}
	if len(messages) == 0 {
		return nil
	}

	const batchSize = 500
	for start := 0; start < len(messages); start += batchSize {
		end := start + batchSize
		if end > len(messages) {
			end = len(messages)
		}
		batch := messages[start:end]
		br, err := p.client.SendEach(ctx, batch)
		if err != nil {
			log.Printf("fcm SendEach failed: %v", err)
			continue
		}
		if br == nil {
			continue
		}
		for i, resp := range br.Responses {
			if resp.Success {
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
				log.Printf("fcm send failed for token: %v", resp.Error)
			}
		}
	}
	return nil
}

func payloadToData(p PushPayload) map[string]string {
	data := map[string]string{"type": p.Type}
	if p.CallID != "" {
		data["call_id"] = p.CallID
	}
	if p.MediaMode != "" {
		data["media_mode"] = p.MediaMode
	}
	if p.CallType != "" {
		data["call_type"] = p.CallType
	}
	if p.CallerID != "" {
		data["caller_id"] = p.CallerID
	}
	if p.CallerName != "" {
		data["caller_name"] = p.CallerName
	}
	if p.ConversationID != "" {
		data["conversation_id"] = p.ConversationID
	}
	if p.RingingExpiresAt != "" {
		data["ringing_expires_at"] = p.RingingExpiresAt
	}
	return data
}

func shouldDropToken(err error) bool {
	return messaging.IsUnregistered(err) ||
		messaging.IsInvalidArgument(err) ||
		messaging.IsSenderIDMismatch(err)
}
