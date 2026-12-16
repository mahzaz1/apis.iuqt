package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// StarredMessage is a personal star on a chat message (WhatsApp-style).
// Only the starring user can see it; peers are unaffected.
type StarredMessage struct {
	ID             bson.ObjectID `bson:"_id,omitempty" json:"id"`
	UserID         bson.ObjectID `bson:"user_id" json:"user_id"`
	ConversationID bson.ObjectID `bson:"conversation_id" json:"conversation_id"`
	MessageID      bson.ObjectID `bson:"message_id" json:"message_id"`
	StarredAt      time.Time     `bson:"starred_at" json:"starred_at"`
}
