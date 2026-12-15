package service

import (
	"context"
	"fmt"
	"time"

	authmodel "apis.iuqt/internal/modules/auth/model"
	"apis.iuqt/internal/modules/chat/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// SharedContactView is the public contact card embedded in messages.
// IsFriend is viewer-relative (not stored): whether the authenticated user is friends with this contact.
type SharedContactView struct {
	UserID       string  `json:"user_id"`
	Username     *string `json:"username"`
	DisplayName  *string `json:"display_name"`
	ProfileImage *string `json:"profile_image"`
	IsFriend     bool    `json:"is_friend"`
}

// SendContactInput sends a contact card into one conversation.
type SendContactInput struct {
	SenderID       bson.ObjectID
	ConversationID string
	ContactUserID  string
}

// ShareContactInput shares a contact card to one or more friends / chats (WhatsApp-style).
type ShareContactInput struct {
	SenderID              bson.ObjectID
	ContactUserID         string
	TargetUserIDs         []string
	TargetConversationIDs []string
}

// ShareContactResult mirrors forward: one entry per destination chat.
type ShareContactResult struct {
	Targets []ForwardTargetResult `json:"targets"`
}

// SendContactMessage posts a contact card into an existing conversation.
func (s *Service) SendContactMessage(ctx context.Context, in SendContactInput) (*MessageResponse, error) {
	conversationID, err := parseObjectID(in.ConversationID, "conversation_id")
	if err != nil {
		return nil, err
	}
	contact, err := s.loadShareableContact(ctx, in.SenderID, in.ContactUserID)
	if err != nil {
		return nil, err
	}
	conv, err := s.chat.FindConversationByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if err := authorizeSendableConversation(conv, in.SenderID); err != nil {
		return nil, err
	}
	return s.persistContactMessage(ctx, conv, in.SenderID, contact)
}

// ShareContact sends a contact card to friends and/or existing conversations.
func (s *Service) ShareContact(ctx context.Context, in ShareContactInput) (*ShareContactResult, error) {
	contact, err := s.loadShareableContact(ctx, in.SenderID, in.ContactUserID)
	if err != nil {
		return nil, err
	}
	if len(in.TargetUserIDs) == 0 && len(in.TargetConversationIDs) == 0 {
		return nil, fmt.Errorf("%w: at least one target_user_ids or target_conversation_ids is required", ErrInvalidInput)
	}
	if len(in.TargetUserIDs)+len(in.TargetConversationIDs) > maxForwardTargets {
		return nil, fmt.Errorf("%w: at most %d share targets", ErrInvalidInput, maxForwardTargets)
	}

	targets, err := s.resolveForwardTargets(ctx, ForwardMessagesInput{
		UserID:                in.SenderID,
		TargetUserIDs:         in.TargetUserIDs,
		TargetConversationIDs: in.TargetConversationIDs,
	})
	if err != nil {
		return nil, err
	}

	out := &ShareContactResult{Targets: make([]ForwardTargetResult, 0, len(targets))}
	for _, target := range targets {
		if err := authorizeSendableConversation(target, in.SenderID); err != nil {
			return nil, err
		}
		msg, err := s.persistContactMessage(ctx, target, in.SenderID, cloneSharedContact(contact))
		if err != nil {
			return nil, err
		}
		out.Targets = append(out.Targets, ForwardTargetResult{
			ConversationID: target.ID.Hex(),
			Messages:       []*MessageResponse{msg},
		})
	}
	return out, nil
}

func (s *Service) persistContactMessage(ctx context.Context, conv *model.Conversation, senderID bson.ObjectID, contact *model.SharedContact) (*MessageResponse, error) {
	now := time.Now().UTC()
	msg := &model.Message{
		ConversationID: conv.ID,
		SenderID:       senderID,
		MessageType:    model.MessageTypeContact,
		Content:        "",
		SharedContact:  contact,
		Status:         model.MessageStatusSent,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	saved, err := s.persistMessage(ctx, conv, msg)
	if err != nil {
		return nil, err
	}
	return s.messageResponseWithSender(ctx, saved, conv)
}

func (s *Service) loadShareableContact(ctx context.Context, senderID bson.ObjectID, contactUserIDRaw string) (*model.SharedContact, error) {
	contactUserID, err := parseObjectID(contactUserIDRaw, "contact_user_id")
	if err != nil {
		return nil, err
	}
	if s.users == nil {
		return nil, fmt.Errorf("user lookup is not configured")
	}
	user, err := s.users.FindByID(ctx, contactUserID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrUserNotFound
	}
	// Own card is allowed; otherwise must be a friend (WhatsApp address-book style).
	if contactUserID != senderID {
		friends, err := s.chat.AreFriends(ctx, senderID, contactUserID)
		if err != nil {
			return nil, err
		}
		if !friends {
			return nil, fmt.Errorf("%w: you can only share contacts who are your friends", ErrForbidden)
		}
	}
	return sharedContactFromUser(user), nil
}

func sharedContactFromUser(user *authmodel.User) *model.SharedContact {
	if user == nil {
		return nil
	}
	return &model.SharedContact{
		UserID:       user.ID,
		Username:     optionalString(user.Username),
		DisplayName:  optionalString(user.DisplayName),
		ProfileImage: optionalString(user.ProfileImage),
	}
}

func cloneSharedContact(c *model.SharedContact) *model.SharedContact {
	if c == nil {
		return nil
	}
	out := &model.SharedContact{UserID: c.UserID}
	if c.Username != nil {
		v := *c.Username
		out.Username = &v
	}
	if c.DisplayName != nil {
		v := *c.DisplayName
		out.DisplayName = &v
	}
	if c.ProfileImage != nil {
		v := *c.ProfileImage
		out.ProfileImage = &v
	}
	return out
}

func toSharedContactView(c *model.SharedContact) *SharedContactView {
	if c == nil || c.UserID.IsZero() {
		return nil
	}
	return &SharedContactView{
		UserID:       c.UserID.Hex(),
		Username:     c.Username,
		DisplayName:  c.DisplayName,
		ProfileImage: c.ProfileImage,
	}
}

func cloneSharedContactView(c *SharedContactView) *SharedContactView {
	if c == nil {
		return nil
	}
	out := *c
	if c.Username != nil {
		v := *c.Username
		out.Username = &v
	}
	if c.DisplayName != nil {
		v := *c.DisplayName
		out.DisplayName = &v
	}
	if c.ProfileImage != nil {
		v := *c.ProfileImage
		out.ProfileImage = &v
	}
	return &out
}

// applySharedContactFriendFlag sets IsFriend for the viewing user (self counts as not needing Add friend → treated as friend for UI messaging of own card is separate).
func (s *Service) applySharedContactFriendFlag(ctx context.Context, viewerID bson.ObjectID, contact *SharedContactView) error {
	if contact == nil || contact.UserID == "" {
		return nil
	}
	oid, err := bson.ObjectIDFromHex(contact.UserID)
	if err != nil {
		return nil
	}
	if oid == viewerID {
		contact.IsFriend = true
		return nil
	}
	friends, err := s.chat.AreFriends(ctx, viewerID, oid)
	if err != nil {
		return err
	}
	contact.IsFriend = friends
	return nil
}

func (s *Service) applyHistorySharedContactFriendFlags(ctx context.Context, viewerID bson.ObjectID, items []HistoryMessageItem) error {
	if s == nil || s.chat == nil || len(items) == 0 {
		return nil
	}
	ids := make([]bson.ObjectID, 0)
	seen := map[string]struct{}{}
	for _, item := range items {
		c := item.SharedContact
		if c == nil || c.UserID == "" {
			continue
		}
		if c.UserID == viewerID.Hex() {
			continue
		}
		if _, ok := seen[c.UserID]; ok {
			continue
		}
		oid, err := bson.ObjectIDFromHex(c.UserID)
		if err != nil {
			continue
		}
		seen[c.UserID] = struct{}{}
		ids = append(ids, oid)
	}
	friendSet := map[string]bool{}
	if len(ids) > 0 {
		var err error
		friendSet, err = s.chat.FriendIDsAmong(ctx, viewerID, ids)
		if err != nil {
			return err
		}
	}
	for i := range items {
		c := items[i].SharedContact
		if c == nil {
			continue
		}
		if c.UserID == viewerID.Hex() {
			c.IsFriend = true
			continue
		}
		c.IsFriend = friendSet[c.UserID]
	}
	return nil
}
