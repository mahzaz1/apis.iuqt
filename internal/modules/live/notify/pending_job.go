package notify

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Pending chat notification job statuses.
const (
	JobStatusPending   = "pending"
	JobStatusLeased    = "leased"
	JobStatusSent      = "sent"
	JobStatusCancelled = "cancelled"
	JobStatusFailed    = "failed"

	JobKindChatMessage = "chat_message"
)

// PendingJob is a durable aggregated chat notification for one recipient+conversation.
type PendingJob struct {
	ID             bson.ObjectID `bson:"_id"`
	UserID         bson.ObjectID `bson:"user_id"`
	ConversationID string        `bson:"conversation_id"`
	Kind           string        `bson:"kind"`

	LatestMessageID string `bson:"latest_message_id"`
	MessageType     string `bson:"message_type,omitempty"`
	Preview         string `bson:"preview,omitempty"`
	SenderID        string `bson:"sender_id,omitempty"`
	SenderName      string `bson:"sender_name,omitempty"`
	GroupName       string `bson:"group_name,omitempty"`

	Status      string    `bson:"status"`
	Attempt     int       `bson:"attempt"`
	NextRunAt   time.Time `bson:"next_run_at"`
	LeaseOwner  string    `bson:"lease_owner,omitempty"`
	LeaseUntil  time.Time `bson:"lease_until,omitempty"`
	Dirty       bool      `bson:"dirty,omitempty"`
	LastError   string    `bson:"last_error,omitempty"`
	CreatedAt   time.Time `bson:"created_at"`
	UpdatedAt   time.Time `bson:"updated_at"`
	TerminalAt *time.Time `bson:"terminal_at,omitempty"` // TTL for sent/cancelled/failed
}

// ChatEnqueueInput is the latest message snapshot for aggregation.
type ChatEnqueueInput struct {
	UserID          bson.ObjectID
	ConversationID  string
	LatestMessageID string
	MessageType     string
	Preview         string
	SenderID        string
	SenderName      string
	GroupName       string
}
