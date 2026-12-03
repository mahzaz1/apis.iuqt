package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// MessageReceipt is a per-user delivery/read state for a group message.
// Private 1:1 messages keep status on the message document itself.
type MessageReceipt struct {
	ID             bson.ObjectID `bson:"_id,omitempty" json:"id"`
	MessageID      bson.ObjectID `bson:"message_id" json:"message_id"`
	ConversationID bson.ObjectID `bson:"conversation_id" json:"conversation_id"`
	UserID         bson.ObjectID `bson:"user_id" json:"user_id"`
	Status         string        `bson:"status" json:"status"`
	DeliveredAt    *time.Time    `bson:"delivered_at,omitempty" json:"delivered_at,omitempty"`
	ReadAt         *time.Time    `bson:"read_at,omitempty" json:"read_at,omitempty"`
	CreatedAt      time.Time     `bson:"created_at" json:"created_at"`
	UpdatedAt      time.Time     `bson:"updated_at" json:"updated_at"`
}
