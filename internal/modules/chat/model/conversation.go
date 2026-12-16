package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Conversation type values.
const (
	ConversationTypePrivate = "private"
	ConversationTypeGroup   = "group"
	// ConversationTypeSelf is the user's permanent notes-to-self thread (one per account).
	ConversationTypeSelf = "self"
)

// Conversation is a chat thread stored in MongoDB.
// Private conversations always have exactly two participants stored in ascending
// ObjectID order. participant_low / participant_high enable a unique index so
// the same pair cannot create duplicate private conversations.
//
// Group conversations keep all current and former members in Participants so
// left/removed users still see the thread in their inbox (same pattern as
// unfriend on private chats). Active membership is Members where left_at is unset.
type Conversation struct {
	ID              bson.ObjectID   `bson:"_id,omitempty" json:"id"`
	Type            string          `bson:"type" json:"type"`
	Participants    []bson.ObjectID `bson:"participants" json:"participants"`
	ParticipantLow  bson.ObjectID   `bson:"participant_low,omitempty" json:"-"`
	ParticipantHigh bson.ObjectID   `bson:"participant_high,omitempty" json:"-"`

	// Group-only fields (omitempty so private docs stay lean).
	Name         string         `bson:"name,omitempty" json:"name,omitempty"`
	Description  string         `bson:"description,omitempty" json:"description,omitempty"`
	ImageMediaID *bson.ObjectID `bson:"image_media_id,omitempty" json:"image_media_id,omitempty"`
	CreatedBy    bson.ObjectID  `bson:"created_by,omitempty" json:"created_by,omitempty"`
	Members      []GroupMember  `bson:"members,omitempty" json:"members,omitempty"`
	Active       *bool          `bson:"active,omitempty" json:"active,omitempty"`

	CreatedAt     time.Time  `bson:"created_at" json:"created_at"`
	UpdatedAt     time.Time  `bson:"updated_at" json:"updated_at"`
	LastMessageAt *time.Time `bson:"last_message_at,omitempty" json:"last_message_at,omitempty"`
	// HiddenFor lists user IDs who deleted/hid this chat for themselves only.
	// Cleared for a user when a new message is posted (chat reappears in their inbox).
	HiddenFor []bson.ObjectID `bson:"hidden_for,omitempty" json:"hidden_for,omitempty"`
	// PinnedMessages are conversation-wide (private + group). Visible to all participants.
	// Anyone may unpin. Entries auto-remove when ExpiresAt passes.
	PinnedMessages []PinnedMessage `bson:"pinned_messages,omitempty" json:"pinned_messages,omitempty"`
}

// PinnedMessage is one message pinned in a conversation (WhatsApp-style shared pin).
type PinnedMessage struct {
	MessageID bson.ObjectID `bson:"message_id" json:"message_id"`
	PinnedBy  bson.ObjectID `bson:"pinned_by" json:"pinned_by"`
	PinnedAt  time.Time     `bson:"pinned_at" json:"pinned_at"`
	ExpiresAt time.Time     `bson:"expires_at" json:"expires_at"`
}

// IsActive reports whether the conversation accepts new messages / membership ops.
// Private conversations and group docs without active=false are treated as active.
func (c *Conversation) IsActive() bool {
	if c == nil {
		return false
	}
	if c.Type == ConversationTypeGroup && c.Active != nil && !*c.Active {
		return false
	}
	return true
}

// FindMember returns the membership entry for userID, if any.
func (c *Conversation) FindMember(userID bson.ObjectID) (GroupMember, bool) {
	if c == nil {
		return GroupMember{}, false
	}
	for _, m := range c.Members {
		if m.UserID == userID {
			return m, true
		}
	}
	return GroupMember{}, false
}

// IsActiveMember reports whether userID is currently in the group (not left/removed).
func (c *Conversation) IsActiveMember(userID bson.ObjectID) bool {
	m, ok := c.FindMember(userID)
	return ok && m.IsActive()
}

// MemberRole returns the role for an active member, or empty if left/absent.
func (c *Conversation) MemberRole(userID bson.ObjectID) string {
	m, ok := c.FindMember(userID)
	if !ok || !m.IsActive() {
		return ""
	}
	return m.Role
}

// IsAdmin reports whether userID is an active admin.
func (c *Conversation) IsAdmin(userID bson.ObjectID) bool {
	return c.MemberRole(userID) == GroupRoleAdmin
}

// ActiveMemberIDs returns user IDs that have not left the group.
func (c *Conversation) ActiveMemberIDs() []bson.ObjectID {
	if c == nil {
		return nil
	}
	out := make([]bson.ObjectID, 0, len(c.Members))
	for _, m := range c.Members {
		if m.IsActive() {
			out = append(out, m.UserID)
		}
	}
	return out
}

// ActiveMemberCount returns the number of members who have not left.
func (c *Conversation) ActiveMemberCount() int {
	return len(c.ActiveMemberIDs())
}

// ActiveAdminCount returns active admins.
func (c *Conversation) ActiveAdminCount() int {
	n := 0
	for _, m := range c.Members {
		if m.IsActive() && m.Role == GroupRoleAdmin {
			n++
		}
	}
	return n
}

// OrderedUserPair returns the two user IDs in ascending ObjectID order.
func OrderedUserPair(a, b bson.ObjectID) (bson.ObjectID, bson.ObjectID) {
	if a.Hex() <= b.Hex() {
		return a, b
	}
	return b, a
}
