package service

import (
	"context"
	"fmt"
	"time"

	"apis.iuqt/internal/modules/chat/model"
	friendsmodel "apis.iuqt/internal/modules/friends/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// ContactDetailResponse is the private-chat contact info panel payload.
type ContactDetailResponse struct {
	ConversationID string                 `json:"conversation_id"`
	Type           string                 `json:"type"`
	User           ContactUser            `json:"user"`
	Relationship   ContactRelationship    `json:"relationship"`
	Conversation   ContactConversationMeta `json:"conversation"`
}

// ContactUser is the other participant's public profile for the contact panel.
type ContactUser struct {
	UserID       string     `json:"user_id"`
	Username     *string    `json:"username"`
	DisplayName  *string    `json:"display_name"`
	Nickname     *string    `json:"nickname,omitempty"`
	ProfileImage *string    `json:"profile_image"`
	Online       bool       `json:"online"`
	LastSeenAt   *time.Time `json:"last_seen_at,omitempty"`
}

// ContactRelationship describes friendship / block state for the viewer.
type ContactRelationship struct {
	Status     string  `json:"status"`
	RequestID  *string `json:"request_id,omitempty"`
	CanMessage bool    `json:"can_message"`
	CanUnfriend bool   `json:"can_unfriend"`
	CanBlock   bool    `json:"can_block"`
	CanUnblock bool    `json:"can_unblock"`
}

// ContactConversationMeta is per-viewer conversation flags.
type ContactConversationMeta struct {
	Pinned        bool       `json:"pinned"`
	Archived      bool       `json:"archived"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	LastMessageAt *time.Time `json:"last_message_at,omitempty"`
}

// GetPrivateContact returns aggregated contact + conversation detail for a private chat.
func (s *Service) GetPrivateContact(ctx context.Context, viewerID bson.ObjectID, conversationIDRaw string) (*ContactDetailResponse, error) {
	conversationID, err := parseObjectID(conversationIDRaw, "conversation_id")
	if err != nil {
		return nil, err
	}

	conv, err := s.chat.FindConversationByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if conv, err = s.authorizeConversationAccess(ctx, conv, viewerID); err != nil {
		return nil, err
	}
	if conv.Type != model.ConversationTypePrivate {
		return nil, fmt.Errorf("%w: contact detail is only for private conversations", ErrInvalidInput)
	}

	peerID, ok := otherParticipant(conv.Participants, viewerID)
	if !ok {
		return nil, ErrForbidden
	}

	user, err := s.users.FindByID(ctx, peerID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrUserNotFound
	}

	online := s.onlineByIDs(ctx, []bson.ObjectID{peerID})[peerID.Hex()]
	contactUser := ContactUser{
		UserID: peerID.Hex(),
		Online: online,
	}
	contactUser.Username = optionalString(user.Username)
	contactUser.DisplayName = optionalString(user.DisplayName)
	contactUser.ProfileImage = optionalString(user.ProfileImage)
	if !online {
		contactUser.LastSeenAt = user.LastSeenAt
	}

	rel := ContactRelationship{
		Status: friendsmodel.RelationNone,
	}
	if s.nicknames != nil {
		nick, err := s.nicknames.GetContactNickname(ctx, viewerID, peerID)
		if err != nil {
			return nil, err
		}
		if nick != "" {
			contactUser.Nickname = optionalString(nick)
		}

		blockedByMe, blockedByOther, err := s.nicknames.FindBlockDirection(ctx, viewerID, peerID)
		if err != nil {
			return nil, err
		}
		switch {
		case blockedByMe:
			rel.Status = friendsmodel.RelationBlocked
			rel.CanUnblock = true
		case blockedByOther:
			rel.Status = friendsmodel.RelationBlockedBy
		default:
			friends, err := s.nicknames.AreFriends(ctx, viewerID, peerID)
			if err != nil {
				return nil, err
			}
			if friends {
				rel.Status = friendsmodel.RelationFriends
				rel.CanMessage = true
				rel.CanUnfriend = true
				rel.CanBlock = true
			} else {
				outgoingID, outgoing, err := s.nicknames.FindPendingRequest(ctx, viewerID, peerID)
				if err != nil {
					return nil, err
				}
				if outgoing {
					rel.Status = friendsmodel.RelationRequestSent
					rel.RequestID = optionalString(outgoingID)
					rel.CanBlock = true
				} else {
					incomingID, incoming, err := s.nicknames.FindPendingRequest(ctx, peerID, viewerID)
					if err != nil {
						return nil, err
					}
					if incoming {
						rel.Status = friendsmodel.RelationRequestReceived
						rel.RequestID = optionalString(incomingID)
						rel.CanBlock = true
					} else {
						rel.Status = friendsmodel.RelationNone
						rel.CanBlock = true
					}
				}
			}
		}
	} else {
		// Fallback without relations lookup: friendship via chat store only.
		friends, err := s.chat.AreFriends(ctx, viewerID, peerID)
		if err != nil {
			return nil, err
		}
		if friends {
			rel.Status = friendsmodel.RelationFriends
			rel.CanMessage = true
			rel.CanUnfriend = true
			rel.CanBlock = true
		} else {
			rel.CanBlock = true
		}
	}

	flags, err := s.chat.GetConversationUserFlags(ctx, viewerID, conversationID)
	if err != nil {
		return nil, err
	}

	return &ContactDetailResponse{
		ConversationID: conv.ID.Hex(),
		Type:           conv.Type,
		User:           contactUser,
		Relationship:   rel,
		Conversation: ContactConversationMeta{
			Pinned:        flags.Pinned,
			Archived:      flags.Archived,
			CreatedAt:     conv.CreatedAt,
			UpdatedAt:     conv.UpdatedAt,
			LastMessageAt: conv.LastMessageAt,
		},
	}, nil
}
