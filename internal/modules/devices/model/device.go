package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// DeviceToken stores a push registration token for a user device.
type DeviceToken struct {
	ID        bson.ObjectID `bson:"_id,omitempty" json:"id"`
	UserID    bson.ObjectID `bson:"user_id" json:"user_id"`
	DeviceID  string        `bson:"device_id" json:"device_id"`
	Token     string        `bson:"token" json:"token"`
	Platform  string        `bson:"platform" json:"platform"` // ios | android
	CreatedAt time.Time     `bson:"created_at" json:"created_at"`
	UpdatedAt time.Time     `bson:"updated_at" json:"updated_at"`
}
