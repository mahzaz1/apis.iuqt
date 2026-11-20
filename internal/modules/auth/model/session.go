package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Session stores a refresh-token session for later validation and revocation.
// The refresh token itself is never stored in plaintext — only its hash.
type Session struct {
	ID               bson.ObjectID `bson:"_id,omitempty" json:"id"`
	UserID           bson.ObjectID `bson:"user_id" json:"user_id"`
	HomeRegion       string        `bson:"home_region" json:"home_region"`
	RefreshTokenHash string        `bson:"refresh_token_hash" json:"-"`
	ExpiresAt        time.Time     `bson:"expires_at" json:"expires_at"`
	CreatedAt        time.Time     `bson:"created_at" json:"created_at"`
	RevokedAt        *time.Time    `bson:"revoked_at,omitempty" json:"revoked_at,omitempty"`
}
