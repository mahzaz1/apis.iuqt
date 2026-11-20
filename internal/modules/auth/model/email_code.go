package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// EmailVerificationCode stores a hashed email verification code for optional email binding.
type EmailVerificationCode struct {
	ID         bson.ObjectID `bson:"_id,omitempty" json:"id"`
	UserID     bson.ObjectID `bson:"user_id" json:"user_id"`
	Email      string        `bson:"email" json:"email"`
	CodeHash   string        `bson:"code_hash" json:"-"`
	Attempts   int           `bson:"attempts" json:"attempts"`
	SendCount  int           `bson:"send_count" json:"send_count"`
	ExpiresAt  time.Time     `bson:"expires_at" json:"expires_at"`
	LastSentAt time.Time     `bson:"last_sent_at" json:"last_sent_at"`
	CreatedAt  time.Time     `bson:"created_at" json:"created_at"`
	UpdatedAt  time.Time     `bson:"updated_at" json:"updated_at"`
}
