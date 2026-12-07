package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// User is the authentication account stored in the regional MongoDB database.
// Phone number is the primary identity for registration and login.
// Email is optional and is never used for registration or login.
// Profile fields (username, display_name, etc.) extend the same document.
type User struct {
	ID            bson.ObjectID `bson:"_id,omitempty" json:"id"`
	PhoneNumber   string        `bson:"phone_number" json:"phone_number"`
	CountryCode   string        `bson:"country_code" json:"country_code"`
	HomeCountry   string        `bson:"home_country" json:"home_country"`
	HomeRegion    string        `bson:"home_region" json:"home_region"`
	Email         string        `bson:"email,omitempty" json:"email,omitempty"`
	EmailVerified bool          `bson:"email_verified" json:"email_verified"`

	// Profile fields. Username is stored normalized (lowercase, trimmed).
	Username     string `bson:"username,omitempty" json:"username,omitempty"`
	DisplayName  string `bson:"display_name,omitempty" json:"display_name,omitempty"`
	// ProfileImage is a client-facing path/URL for the avatar (local media path preferred).
	ProfileImage string `bson:"profile_image,omitempty" json:"profile_image,omitempty"`
	// ProfileImageMediaID links to the local media document when the avatar was uploaded to this server.
	ProfileImageMediaID *bson.ObjectID `bson:"profile_image_media_id,omitempty" json:"profile_image_media_id,omitempty"`
	Gender              string         `bson:"gender,omitempty" json:"gender,omitempty"`
	Address             string         `bson:"address,omitempty" json:"address,omitempty"`

	// LastSeenAt is set when the user goes fully offline (no active WebSocket).
	// Null/omitted while online or if they have never connected.
	LastSeenAt *time.Time `bson:"last_seen_at,omitempty" json:"last_seen_at,omitempty"`

	CreatedAt time.Time `bson:"created_at" json:"created_at"`
	UpdatedAt time.Time `bson:"updated_at" json:"updated_at"`
}
