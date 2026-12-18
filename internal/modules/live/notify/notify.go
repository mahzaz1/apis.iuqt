package notify

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Push payload type constants delivered via push extras["type"].
const (
	TypeIncomingCall    = "incoming_call"
	TypeCallCancelled   = "call_cancelled"
	TypeCallEnded       = "call_ended"
	TypeCallMissed      = "call_missed"
	TypeNewMessage      = "new_message"
	TypeFriendRequest   = "friend_request"
	TypeFriendAccepted  = "friend_accepted"
	TypeGroupAdded      = "group_added"
	TypeGroupRemoved    = "group_removed"
	TypeSessionReplaced = "session_replaced"
)

// PushPayload is data delivered via push notification extras.
type PushPayload struct {
	Type string `json:"type"`

	// Call signaling
	CallID           string `json:"call_id,omitempty"`
	MediaMode        string `json:"media_mode,omitempty"`
	CallType         string `json:"call_type,omitempty"`
	CallerID         string `json:"caller_id,omitempty"`
	CallerName       string `json:"caller_name,omitempty"`
	ConversationID   string `json:"conversation_id,omitempty"`
	RingingExpiresAt string `json:"ringing_expires_at,omitempty"`

	// Chat messages
	MessageID   string `json:"message_id,omitempty"`
	MessageType string `json:"message_type,omitempty"`
	Preview     string `json:"preview,omitempty"`
	SenderID    string `json:"sender_id,omitempty"`
	SenderName  string `json:"sender_name,omitempty"`
	// UnreadCount is conversation unread from Mongo (source of truth) at send time.
	UnreadCount int64 `json:"unread_count,omitempty"`

	// Friends / groups / session
	RequestID string `json:"request_id,omitempty"`
	UserID    string `json:"user_id,omitempty"`
	UserName  string `json:"user_name,omitempty"`
	GroupName string `json:"group_name,omitempty"`
}

// PushSender delivers background notifications. Implementations may be Noop or LoggingPush.
type PushSender interface {
	SendToUsers(ctx context.Context, userIDs []bson.ObjectID, payload PushPayload) error
}

// NoopPush ignores push delivery (used when no provider is configured).
type NoopPush struct{}

func (NoopPush) SendToUsers(context.Context, []bson.ObjectID, PushPayload) error {
	return nil
}

// WSNotifier delivers WebSocket envelopes to users.
type WSNotifier interface {
	NotifyUsers(userIDs []bson.ObjectID, eventType string, data any)
}

// NoopWS ignores WebSocket fanout (tests).
type NoopWS struct{}

func (NoopWS) NotifyUsers([]bson.ObjectID, string, any) {}
