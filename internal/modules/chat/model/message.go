package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Message type values. Additional types (file, etc.) can be added later.
const (
	MessageTypeText     = "text"
	MessageTypeImage    = "image"
	MessageTypeVideo    = "video"
	MessageTypeAudio    = "audio"
	MessageTypeDocument = "document"
	MessageTypeContact  = "contact"
)

// Conversation media gallery tab filters (WhatsApp-style friend/group info).
const (
	GalleryTypeImage    = "image"
	GalleryTypeVideo    = "video"
	GalleryTypeAudio    = "audio"
	GalleryTypeDocument = "document"
	GalleryTypeLinks    = "links"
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
	ID             bson.ObjectID `bson:"_id,omitempty" json:"id"`
	ConversationID bson.ObjectID `bson:"conversation_id" json:"conversation_id"`
	SenderID       bson.ObjectID `bson:"sender_id" json:"sender_id"`
	// ReceiverID is set for private 1:1 messages only; omitted for group messages.
	ReceiverID      bson.ObjectID  `bson:"receiver_id,omitempty" json:"receiver_id,omitempty"`
	MessageType     string         `bson:"message_type" json:"message_type"`
	Content         string         `bson:"content" json:"content"`
	MediaID         *bson.ObjectID `bson:"media_id,omitempty" json:"media_id,omitempty"`
	DurationSeconds *int           `bson:"duration_seconds,omitempty" json:"duration_seconds,omitempty"`
	// ReplyToMessageID is set when this message is a reply (WhatsApp-style quote).
	ReplyToMessageID *bson.ObjectID `bson:"reply_to_message_id,omitempty" json:"reply_to_message_id,omitempty"`
	// SharedContact is set when MessageType is contact (WhatsApp-style contact card).
	SharedContact *SharedContact `bson:"shared_contact,omitempty" json:"shared_contact,omitempty"`
	// Status is the private-message delivery state. Group receipts live in message_receipts.
	Status      string     `bson:"status" json:"status"`
	DeliveredAt *time.Time `bson:"delivered_at,omitempty" json:"delivered_at,omitempty"`
	ReadAt      *time.Time `bson:"read_at,omitempty" json:"read_at,omitempty"`
	// DeletedFor lists user IDs who hid this message for themselves only ("delete for me").
	// The message document stays; other participants keep seeing it until they delete it too.
	DeletedFor []bson.ObjectID `bson:"deleted_for,omitempty" json:"deleted_for,omitempty"`
	// DeletedForEveryoneAt is set when the sender deletes the message for everyone.
	// Content/media are cleared; clients show a tombstone. The row stays for history order.
	DeletedForEveryoneAt *time.Time `bson:"deleted_for_everyone_at,omitempty" json:"deleted_for_everyone_at,omitempty"`
	// EditedAt is set when the sender edits a text message (shown as "edited" to everyone).
	EditedAt *time.Time `bson:"edited_at,omitempty" json:"edited_at,omitempty"`
	// Forwarded is true when this message was forwarded (WhatsApp-style label).
	Forwarded bool `bson:"forwarded,omitempty" json:"forwarded,omitempty"`
	// ForwardCount is how many times this content has been forwarded in a chain.
	// Clients show "Forwarded many times" when ForwardCount >= 5.
	ForwardCount int `bson:"forward_count,omitempty" json:"forward_count,omitempty"`
	CreatedAt    time.Time `bson:"created_at" json:"created_at"`
	UpdatedAt    time.Time `bson:"updated_at" json:"updated_at"`
}

// SharedContact is a snapshot of a user shared as a contact card in chat.
type SharedContact struct {
	UserID       bson.ObjectID `bson:"user_id" json:"user_id"`
	Username     *string       `bson:"username,omitempty" json:"username,omitempty"`
	DisplayName  *string       `bson:"display_name,omitempty" json:"display_name,omitempty"`
	ProfileImage *string       `bson:"profile_image,omitempty" json:"profile_image,omitempty"`
}
