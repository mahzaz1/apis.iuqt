package notify

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// PushPayload is a data-only FCM payload for call signaling.
type PushPayload struct {
	Type              string `json:"type"` // incoming_call | call_cancelled | call_ended | call_missed
	CallID            string `json:"call_id"`
	MediaMode         string `json:"media_mode,omitempty"`
	CallType          string `json:"call_type,omitempty"`
	CallerID          string `json:"caller_id,omitempty"`
	CallerName        string `json:"caller_name,omitempty"`
	ConversationID    string `json:"conversation_id,omitempty"`
	RingingExpiresAt  string `json:"ringing_expires_at,omitempty"`
}

// PushSender delivers background notifications. Implementations may be Noop or FCM.
type PushSender interface {
	SendToUsers(ctx context.Context, userIDs []bson.ObjectID, payload PushPayload) error
}

// NoopPush ignores push delivery (used when FCM is not configured).
type NoopPush struct{}

func (NoopPush) SendToUsers(context.Context, []bson.ObjectID, PushPayload) error { return nil }

// WSNotifier delivers WebSocket envelopes to users.
type WSNotifier interface {
	NotifyUsers(userIDs []bson.ObjectID, eventType string, data any)
}

// NoopWS ignores WebSocket fanout (tests).
type NoopWS struct{}

func (NoopWS) NotifyUsers([]bson.ObjectID, string, any) {}
