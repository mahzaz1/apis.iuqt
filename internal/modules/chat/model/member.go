package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Group member role values.
const (
	GroupRoleAdmin  = "admin"
	GroupRoleMember = "member"
)

// Group limits enforced by the service layer.
const (
	MaxGroupMembers       = 50
	MaxGroupNameLength    = 100
	MaxGroupDescLength    = 500
	MaxGroupNicknameLength = 50
)

// GroupMember is a role-bearing membership entry on a group conversation.
// LeftAt is set when the user leaves or is removed. Former members stay on the
// conversation Participants list (like unfriend keeps private history) so the
// thread remains visible with can_message=false.
// Nickname is an optional per-group display name chosen by the member; visible
// to everyone in the group when set.
type GroupMember struct {
	UserID   bson.ObjectID `bson:"user_id" json:"user_id"`
	Role     string        `bson:"role" json:"role"`
	JoinedAt time.Time     `bson:"joined_at" json:"joined_at"`
	LeftAt   *time.Time    `bson:"left_at,omitempty" json:"left_at,omitempty"`
	Nickname string        `bson:"nickname,omitempty" json:"nickname,omitempty"`
}

// IsActive reports whether this membership can still send messages.
func (m GroupMember) IsActive() bool {
	return m.LeftAt == nil
}
