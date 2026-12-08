package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// ConversationUserState stores per-user preferences for a conversation
// (pin/archive are private to that user — the peer is unaffected).
type ConversationUserState struct {
	ID             bson.ObjectID `bson:"_id,omitempty" json:"id"`
	UserID         bson.ObjectID `bson:"user_id" json:"user_id"`
	ConversationID bson.ObjectID `bson:"conversation_id" json:"conversation_id"`
	Archived       bool          `bson:"archived" json:"archived"`
	ArchivedAt     *time.Time    `bson:"archived_at,omitempty" json:"archived_at,omitempty"`
	Pinned         bool          `bson:"pinned" json:"pinned"`
	PinnedAt       *time.Time    `bson:"pinned_at,omitempty" json:"pinned_at,omitempty"`
	UpdatedAt      time.Time     `bson:"updated_at" json:"updated_at"`
	CreatedAt      time.Time     `bson:"created_at" json:"created_at"`
}
