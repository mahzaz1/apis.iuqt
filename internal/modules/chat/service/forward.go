package service

import (
	"context"
	"fmt"
	"sort"
	"time"

	"apis.iuqt/internal/modules/chat/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

const (
	maxForwardMessageIDs     = 20
	maxForwardTargets        = 5
	forwardedManyTimesAfter  = 5
)

// ForwardMessagesInput forwards one or more visible messages to friends / chats.
type ForwardMessagesInput struct {
	UserID               bson.ObjectID
	SourceConversationID string
	MessageIDs           []string
	// TargetUserIDs are friends — private conversations are created/fetched for each.
	TargetUserIDs []string
	// TargetConversationIDs are existing private/group chats the sender can message.
	TargetConversationIDs []string
}

// ForwardTargetResult is one destination after a forward batch.
type ForwardTargetResult struct {
	ConversationID string             `json:"conversation_id"`
	Messages       []*MessageResponse `json:"messages"`
}

// ForwardMessagesResult is returned after forwarding to one or more targets.
type ForwardMessagesResult struct {
	Targets []ForwardTargetResult `json:"targets"`
}

// ForwardMessages copies selected messages into target chats with forwarded=true.
// Reply quotes are not preserved (WhatsApp behavior). Order is chronological by created_at.
func (s *Service) ForwardMessages(ctx context.Context, in ForwardMessagesInput) (*ForwardMessagesResult, error) {
	sourceConversationID, err := parseObjectID(in.SourceConversationID, "source_conversation_id")
	if err != nil {
		return nil, err
	}
	if len(in.MessageIDs) == 0 {
		return nil, fmt.Errorf("%w: message_ids is required", ErrInvalidInput)
	}
	if len(in.MessageIDs) > maxForwardMessageIDs {
		return nil, fmt.Errorf("%w: message_ids must contain at most %d items", ErrInvalidInput, maxForwardMessageIDs)
	}
	if len(in.TargetUserIDs) == 0 && len(in.TargetConversationIDs) == 0 {
		return nil, fmt.Errorf("%w: at least one target_user_ids or target_conversation_ids is required", ErrInvalidInput)
	}
	if len(in.TargetUserIDs)+len(in.TargetConversationIDs) > maxForwardTargets {
		return nil, fmt.Errorf("%w: at most %d forward targets", ErrInvalidInput, maxForwardTargets)
	}

	messageIDs, err := parseUniqueObjectIDs(in.MessageIDs, "message_ids")
	if err != nil {
		return nil, err
	}

	sourceConv, err := s.chat.FindConversationByID(ctx, sourceConversationID)
	if err != nil {
		return nil, err
	}
	if sourceConv, err = s.authorizeConversationAccess(ctx, sourceConv, in.UserID); err != nil {
		return nil, err
	}

	rows, err := s.chat.FindMessagesByIDs(ctx, messageIDs)
	if err != nil {
		return nil, err
	}
	if len(rows) != len(messageIDs) {
		return nil, ErrMessageNotFound
	}

	byID := make(map[string]model.Message, len(rows))
	for _, msg := range rows {
		byID[msg.ID.Hex()] = msg
	}
	ordered := make([]model.Message, 0, len(messageIDs))
	for _, id := range messageIDs {
		msg, ok := byID[id.Hex()]
		if !ok {
			return nil, ErrMessageNotFound
		}
		if msg.ConversationID != sourceConversationID {
			return nil, fmt.Errorf("%w: message does not belong to source conversation", ErrInvalidInput)
		}
		if messageDeletedForEveryone(msg) {
			return nil, fmt.Errorf("%w: deleted messages cannot be forwarded", ErrInvalidInput)
		}
		if messageHiddenForUser(msg, in.UserID) {
			return nil, fmt.Errorf("%w: message is not available", ErrForbidden)
		}
		ordered = append(ordered, msg)
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].CreatedAt.Equal(ordered[j].CreatedAt) {
			return ordered[i].ID.Hex() < ordered[j].ID.Hex()
		}
		return ordered[i].CreatedAt.Before(ordered[j].CreatedAt)
	})

	targets, err := s.resolveForwardTargets(ctx, in)
	if err != nil {
		return nil, err
	}

	out := &ForwardMessagesResult{Targets: make([]ForwardTargetResult, 0, len(targets))}
	for _, target := range targets {
		if err := authorizeSendableConversation(target, in.UserID); err != nil {
			return nil, err
		}
		created := make([]*MessageResponse, 0, len(ordered))
		for _, src := range ordered {
			copied, err := s.forwardOneMessage(ctx, target, in.UserID, src)
			if err != nil {
				return nil, err
			}
			created = append(created, copied)
		}
		out.Targets = append(out.Targets, ForwardTargetResult{
			ConversationID: target.ID.Hex(),
			Messages:       created,
		})
	}
	return out, nil
}

func (s *Service) resolveForwardTargets(ctx context.Context, in ForwardMessagesInput) ([]*model.Conversation, error) {
	seen := map[string]struct{}{}
	out := make([]*model.Conversation, 0, len(in.TargetUserIDs)+len(in.TargetConversationIDs))

	for _, raw := range in.TargetUserIDs {
		receiverID, err := parseObjectID(raw, "target_user_ids")
		if err != nil {
			return nil, err
		}
		if receiverID == in.UserID {
			return nil, fmt.Errorf("%w: cannot forward to yourself", ErrInvalidInput)
		}
		convResp, err := s.GetOrCreatePrivateConversation(ctx, GetOrCreatePrivateInput{
			SenderID:   in.UserID,
			ReceiverID: receiverID.Hex(),
		})
		if err != nil {
			return nil, err
		}
		conv, err := s.chat.FindConversationByID(ctx, mustObjectID(convResp.ID))
		if err != nil {
			return nil, err
		}
		if conv == nil {
			return nil, ErrConversationNotFound
		}
		if _, ok := seen[conv.ID.Hex()]; ok {
			continue
		}
		seen[conv.ID.Hex()] = struct{}{}
		out = append(out, conv)
	}

	for _, raw := range in.TargetConversationIDs {
		conversationID, err := parseObjectID(raw, "target_conversation_ids")
		if err != nil {
			return nil, err
		}
		if _, ok := seen[conversationID.Hex()]; ok {
			continue
		}
		conv, err := s.chat.FindConversationByID(ctx, conversationID)
		if err != nil {
			return nil, err
		}
		if conv, err = s.authorizeConversationAccess(ctx, conv, in.UserID); err != nil {
			return nil, err
		}
		seen[conversationID.Hex()] = struct{}{}
		out = append(out, conv)
	}
	return out, nil
}

func (s *Service) forwardOneMessage(ctx context.Context, target *model.Conversation, senderID bson.ObjectID, src model.Message) (*MessageResponse, error) {
	now := time.Now().UTC()
	count := 1
	if src.Forwarded || src.ForwardCount > 0 {
		count = src.ForwardCount
		if count < 1 {
			count = 1
		}
		count++
	}
	msg := &model.Message{
		ConversationID:  target.ID,
		SenderID:        senderID,
		MessageType:     src.MessageType,
		Content:         src.Content,
		MediaID:         cloneObjectIDPtr(src.MediaID),
		DurationSeconds: cloneIntPtr(src.DurationSeconds),
		SharedContact:   cloneSharedContact(src.SharedContact),
		Status:          model.MessageStatusSent,
		Forwarded:       true,
		ForwardCount:    count,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	saved, err := s.persistMessage(ctx, target, msg)
	if err != nil {
		return nil, err
	}
	return s.messageResponseWithSender(ctx, saved, target)
}

func messageHiddenForUser(msg model.Message, userID bson.ObjectID) bool {
	for _, id := range msg.DeletedFor {
		if id == userID {
			return true
		}
	}
	return false
}

func cloneObjectIDPtr(id *bson.ObjectID) *bson.ObjectID {
	if id == nil || id.IsZero() {
		return nil
	}
	cp := *id
	return &cp
}

func mustObjectID(hex string) bson.ObjectID {
	oid, err := bson.ObjectIDFromHex(hex)
	if err != nil {
		return bson.ObjectID{}
	}
	return oid
}

func forwardedManyTimes(count int) bool {
	return count >= forwardedManyTimesAfter
}
