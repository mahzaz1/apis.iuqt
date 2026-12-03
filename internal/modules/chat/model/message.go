package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Message type values. Additional types (file, etc.) can be added later.
const (
	MessageTypeText  = "text"
	MessageTypeImage = "image"
	MessageTypeVideo = "video"
	MessageTypeAudio = "audio"
)

// Message delivery / read status values.
const (
	MessageStatusSent      = "sent"
	MessageStatusDelivered = "delivered"
	MessageStatusRead      = "read"
)

// Message is a single chat message stored in MongoDB.
// Content holds text for text messages. Media messages reference media via MediaID
// and keep Content empty. Binary media is never stored on the message document.
// DurationSeconds is optional metadata for audio/voice notes.
type Message struct {
	ID              bson.ObjectID  `bson:"_id,omitempty" json:"id"`
	ConversationID  bson.ObjectID  `bson:"conversation_id" json:"conversation_id"`
	SenderID        bson.ObjectID  `bson:"sender_id" json:"sender_id"`
	// ReceiverID is set for private 1:1 messages only; omitted for group messages.
	ReceiverID      bson.ObjectID  `bson:"receiver_id,omitempty" json:"receiver_id,omitempty"`
	MessageType     string         `bson:"message_type" json:"message_type"`
	Content         string         `bson:"content" json:"content"`
	MediaID         *bson.ObjectID `bson:"media_id,omitempty" json:"media_id,omitempty"`
	DurationSeconds *int           `bson:"duration_seconds,omitempty" json:"duration_seconds,omitempty"`
	// Status is the private-message delivery state. Group receipts live in message_receipts.
	Status          string         `bson:"status" json:"status"`
	DeliveredAt     *time.Time     `bson:"delivered_at,omitempty" json:"delivered_at,omitempty"`
	ReadAt          *time.Time     `bson:"read_at,omitempty" json:"read_at,omitempty"`
	CreatedAt       time.Time      `bson:"created_at" json:"created_at"`
	UpdatedAt       time.Time      `bson:"updated_at" json:"updated_at"`
}
