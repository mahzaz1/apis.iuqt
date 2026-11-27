package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Conversation type values.
const (
	ConversationTypePrivate = "private"
	// ConversationTypeGroup is reserved for a future group-chat feature.
	ConversationTypeGroup = "group"
)

// Conversation is a chat thread stored in MongoDB.
// Private conversations always have exactly two participants stored in ascending
// ObjectID order. participant_low / participant_high enable a unique index so
// the same pair cannot create duplicate private conversations.
// Group conversations can reuse Participants without those pair fields.
type Conversation struct {
	ID              bson.ObjectID   `bson:"_id,omitempty" json:"id"`
	Type            string          `bson:"type" json:"type"`
	Participants    []bson.ObjectID `bson:"participants" json:"participants"`
	ParticipantLow  bson.ObjectID   `bson:"participant_low,omitempty" json:"-"`
	ParticipantHigh bson.ObjectID   `bson:"participant_high,omitempty" json:"-"`
	CreatedAt       time.Time       `bson:"created_at" json:"created_at"`
	UpdatedAt       time.Time       `bson:"updated_at" json:"updated_at"`
	LastMessageAt   *time.Time      `bson:"last_message_at,omitempty" json:"last_message_at,omitempty"`
}

// OrderedUserPair returns the two user IDs in ascending ObjectID order.
func OrderedUserPair(a, b bson.ObjectID) (bson.ObjectID, bson.ObjectID) {
	if a.Hex() <= b.Hex() {
		return a, b
	}
	return b, a
}
