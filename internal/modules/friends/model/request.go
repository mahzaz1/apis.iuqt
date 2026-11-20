package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Friend request status values.
const (
	StatusPending   = "pending"
	StatusAccepted  = "accepted"
	StatusRejected  = "rejected"
	StatusCancelled = "cancelled"
	StatusRemoved   = "removed"
)

// Relationship status values returned by the friendship status API.
const (
	RelationNone            = "none"
	RelationRequestSent     = "request_sent"
	RelationRequestReceived = "request_received"
	RelationFriends         = "friends"
)

// FriendRequest is a friendship invitation stored in MongoDB.
type FriendRequest struct {
	ID         bson.ObjectID `bson:"_id,omitempty" json:"id"`
	SenderID   bson.ObjectID `bson:"sender_id" json:"sender_id"`
	ReceiverID bson.ObjectID `bson:"receiver_id" json:"receiver_id"`
	Status     string        `bson:"status" json:"status"`
	CreatedAt  time.Time     `bson:"created_at" json:"created_at"`
	UpdatedAt  time.Time     `bson:"updated_at" json:"updated_at"`
}

// Friendship is a single undirected accepted relationship between two users.
// UserLow/UserHigh are the pair ObjectIDs in ascending order to guarantee uniqueness.
type Friendship struct {
	ID        bson.ObjectID `bson:"_id,omitempty" json:"id"`
	UserLow   bson.ObjectID `bson:"user_low" json:"user_low"`
	UserHigh  bson.ObjectID `bson:"user_high" json:"user_high"`
	CreatedAt time.Time     `bson:"created_at" json:"created_at"`
}

// OrderedUserPair returns the two user IDs in ascending ObjectID order.
func OrderedUserPair(a, b bson.ObjectID) (bson.ObjectID, bson.ObjectID) {
	if a.Hex() <= b.Hex() {
		return a, b
	}
	return b, a
}
