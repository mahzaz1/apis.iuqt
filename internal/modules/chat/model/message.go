package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Message type values. Additional types (image, video, file, etc.) can be added later.
const (
	MessageTypeText = "text"
)

// Message delivery / read status values.
const (
	MessageStatusSent      = "sent"
	MessageStatusDelivered = "delivered"
	MessageStatusRead      = "read"
)

// Message is a single chat message stored in MongoDB.
// Content holds text (or a caption later). Media and region-sync metadata can be
// added as optional fields without changing the core identity of a message.
type Message struct {
	ID             bson.ObjectID `bson:"_id,omitempty" json:"id"`
	ConversationID bson.ObjectID `bson:"conversation_id" json:"conversation_id"`
	SenderID       bson.ObjectID `bson:"sender_id" json:"sender_id"`
	ReceiverID     bson.ObjectID `bson:"receiver_id" json:"receiver_id"`
	MessageType    string        `bson:"message_type" json:"message_type"`
	Content        string        `bson:"content" json:"content"`
	Status         string        `bson:"status" json:"status"`
	DeliveredAt    *time.Time    `bson:"delivered_at,omitempty" json:"delivered_at,omitempty"`
	ReadAt         *time.Time    `bson:"read_at,omitempty" json:"read_at,omitempty"`
	CreatedAt      time.Time     `bson:"created_at" json:"created_at"`
	UpdatedAt      time.Time     `bson:"updated_at" json:"updated_at"`
}
