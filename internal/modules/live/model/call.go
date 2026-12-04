package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Call type values.
const (
	CallTypePrivate = "private"
	CallTypeGroup   = "group"
)

// Media mode values.
const (
	MediaModeVoice = "voice"
	MediaModeVideo = "video"
)

// Call scope values (logical classification; same LiveKit project for both).
const (
	CallScopeLocal         = "local"
	CallScopeInternational = "international"
)

// Call status values.
const (
	CallStatusRinging = "ringing"
	CallStatusActive  = "active"
	CallStatusEnded   = "ended"
)

// Ended reason values.
const (
	EndedReasonDeclined     = "declined"
	EndedReasonCancelled    = "cancelled"
	EndedReasonMissed       = "missed"
	EndedReasonBusy         = "busy"
	EndedReasonCompleted    = "completed"
	EndedReasonFailed       = "failed"
	EndedReasonDisconnected = "disconnected"
)

// Participant role values.
const (
	ParticipantRoleCaller = "caller"
	ParticipantRoleCallee = "callee"
	ParticipantRoleHost   = "host"
	ParticipantRoleMember = "member"
)

// Participant status values.
const (
	ParticipantStatusRinging  = "ringing"
	ParticipantStatusJoined   = "joined"
	ParticipantStatusDeclined = "declined"
	ParticipantStatusLeft     = "left"
	ParticipantStatusMissed   = "missed"
	ParticipantStatusBusy     = "busy"
)

// DefaultLiveKitConfigID is the single-project config id used now.
const DefaultLiveKitConfigID = "default"

// CallParticipant is one person involved in a call.
type CallParticipant struct {
	UserID          bson.ObjectID `bson:"user_id" json:"user_id"`
	Role            string        `bson:"role" json:"role"`
	Status          string        `bson:"status" json:"status"`
	HomeCountry     string        `bson:"home_country" json:"home_country"`
	LiveKitIdentity string        `bson:"livekit_identity" json:"livekit_identity"`
	InvitedAt       time.Time     `bson:"invited_at" json:"invited_at"`
	JoinedAt        *time.Time    `bson:"joined_at,omitempty" json:"joined_at,omitempty"`
	LeftAt          *time.Time    `bson:"left_at,omitempty" json:"left_at,omitempty"`
}

// Call is the authoritative call lifecycle document.
type Call struct {
	ID                 bson.ObjectID     `bson:"_id,omitempty" json:"id"`
	Type               string            `bson:"type" json:"type"`
	MediaMode          string            `bson:"media_mode" json:"media_mode"`
	CallScope          string            `bson:"call_scope" json:"call_scope"`
	Status             string            `bson:"status" json:"status"`
	EndedReason        string            `bson:"ended_reason,omitempty" json:"ended_reason,omitempty"`
	ConversationID     *bson.ObjectID    `bson:"conversation_id,omitempty" json:"conversation_id,omitempty"`
	CreatedBy          bson.ObjectID     `bson:"created_by" json:"created_by"`
	ParticipantUserIDs []bson.ObjectID   `bson:"participant_user_ids" json:"participant_user_ids"`
	Countries          []string          `bson:"countries" json:"countries"`
	Participants       []CallParticipant `bson:"participants" json:"participants"`
	LiveKitRoomName    string            `bson:"livekit_room_name" json:"livekit_room_name"`
	LiveKitConfigID    string            `bson:"livekit_config_id" json:"livekit_config_id"`
	ClientRequestID    string            `bson:"client_request_id,omitempty" json:"client_request_id,omitempty"`
	RingingExpiresAt   time.Time         `bson:"ringing_expires_at" json:"ringing_expires_at"`
	AnsweredAt         *time.Time        `bson:"answered_at,omitempty" json:"answered_at,omitempty"`
	EndedAt            *time.Time        `bson:"ended_at,omitempty" json:"ended_at,omitempty"`
	DurationSeconds    *int              `bson:"duration_seconds,omitempty" json:"duration_seconds,omitempty"`
	CreatedAt          time.Time         `bson:"created_at" json:"created_at"`
	UpdatedAt          time.Time         `bson:"updated_at" json:"updated_at"`
	Version            int               `bson:"version" json:"version"`
}

// FindParticipant returns the participant entry for userID.
func (c *Call) FindParticipant(userID bson.ObjectID) (CallParticipant, bool) {
	if c == nil {
		return CallParticipant{}, false
	}
	for _, p := range c.Participants {
		if p.UserID == userID {
			return p, true
		}
	}
	return CallParticipant{}, false
}

// IsParticipant reports whether userID is on the call.
func (c *Call) IsParticipant(userID bson.ObjectID) bool {
	_, ok := c.FindParticipant(userID)
	return ok
}

// JoinedCount returns how many participants are currently joined.
func (c *Call) JoinedCount() int {
	if c == nil {
		return 0
	}
	n := 0
	for _, p := range c.Participants {
		if p.Status == ParticipantStatusJoined {
			n++
		}
	}
	return n
}

// ClassifyScope returns local if all countries match, else international.
func ClassifyScope(countries []string) string {
	if len(countries) == 0 {
		return CallScopeLocal
	}
	first := countries[0]
	for _, c := range countries[1:] {
		if c != first {
			return CallScopeInternational
		}
	}
	return CallScopeLocal
}

// UniqueCountries returns distinct non-empty country codes.
func UniqueCountries(countries []string) []string {
	seen := make(map[string]struct{}, len(countries))
	out := make([]string, 0, len(countries))
	for _, c := range countries {
		if c == "" {
			continue
		}
		if _, ok := seen[c]; ok {
			continue
		}
		seen[c] = struct{}{}
		out = append(out, c)
	}
	return out
}
