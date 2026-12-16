package service

import (
	"context"
	"fmt"
	"time"

	"apis.iuqt/internal/modules/chat/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// StarMessageInput stars a message for the authenticated user only.
type StarMessageInput struct {
	UserID         bson.ObjectID
	ConversationID string
	MessageID      string
}

// UnstarMessageInput removes the caller's personal star.
type UnstarMessageInput struct {
	UserID         bson.ObjectID
	ConversationID string
	MessageID      string
}

// ListStarredMessagesInput lists the caller's starred messages (WhatsApp-style).
type ListStarredMessagesInput struct {
	UserID         bson.ObjectID
	ConversationID string // optional filter
	LimitRaw       string
	OffsetRaw      string
}

// StarMessageResult is returned after star / unstar (WS sync to the caller's devices).
type StarMessageResult struct {
	ConversationID string    `json:"conversation_id"`
	MessageID      string    `json:"message_id"`
	Starred        bool      `json:"starred"`
	StarredAt      time.Time `json:"starred_at,omitempty"`
	UserID         string    `json:"user_id"`
}

// StarredMessageItem is one row in the personal starred-messages list.
type StarredMessageItem struct {
	MessageID      string         `json:"message_id"`
	ConversationID string         `json:"conversation_id"`
	SenderID       string         `json:"sender_id"`
	Sender         *MessageSender `json:"sender,omitempty"`
	MessageType    string         `json:"message_type"`
	Content        string         `json:"content"`
	MediaID        *string        `json:"media_id,omitempty"`
	Filename       *string        `json:"filename,omitempty"`
	Deleted        bool           `json:"deleted"`
	StarredAt      time.Time      `json:"starred_at"`
	CreatedAt      time.Time      `json:"created_at"`
}

// StarredMessageListResponse is a paginated personal starred list.
type StarredMessageListResponse struct {
	Items  []StarredMessageItem `json:"items"`
	Total  int64                `json:"total"`
	Limit  int64                `json:"limit"`
	Offset int64                `json:"offset"`
}

// StarMessage marks a message as starred for the caller only (peers never see it).
func (s *Service) StarMessage(ctx context.Context, in StarMessageInput) (*StarMessageResult, error) {
	conversationID, err := parseObjectID(in.ConversationID, "conversation_id")
	if err != nil {
		return nil, err
	}
	messageID, err := parseObjectID(in.MessageID, "message_id")
	if err != nil {
		return nil, err
	}

	conv, err := s.chat.FindConversationByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if conv, err = s.authorizeConversationAccess(ctx, conv, in.UserID); err != nil {
		return nil, err
	}

	msgs, err := s.chat.FindMessagesByIDs(ctx, []bson.ObjectID{messageID})
	if err != nil {
		return nil, err
	}
	if len(msgs) != 1 {
		return nil, ErrMessageNotFound
	}
	msg := msgs[0]
	if msg.ConversationID != conversationID {
		return nil, fmt.Errorf("%w: message does not belong to this conversation", ErrInvalidInput)
	}
	if messageHiddenForUser(msg, in.UserID) {
		return nil, ErrMessageNotFound
	}
	if messageDeletedForEveryone(msg) {
		return nil, fmt.Errorf("%w: deleted messages cannot be starred", ErrInvalidInput)
	}

	starredAt := time.Now().UTC()
	star, err := s.chat.StarMessage(ctx, in.UserID, conversationID, messageID, starredAt)
	if err != nil {
		return nil, err
	}
	if star != nil && !star.StarredAt.IsZero() {
		starredAt = star.StarredAt
	}
	return &StarMessageResult{
		ConversationID: conversationID.Hex(),
		MessageID:      messageID.Hex(),
		Starred:        true,
		StarredAt:      starredAt,
		UserID:         in.UserID.Hex(),
	}, nil
}

// UnstarMessage removes the caller's star. Idempotent.
func (s *Service) UnstarMessage(ctx context.Context, in UnstarMessageInput) (*StarMessageResult, error) {
	conversationID, err := parseObjectID(in.ConversationID, "conversation_id")
	if err != nil {
		return nil, err
	}
	messageID, err := parseObjectID(in.MessageID, "message_id")
	if err != nil {
		return nil, err
	}

	conv, err := s.chat.FindConversationByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if _, err = s.authorizeConversationAccess(ctx, conv, in.UserID); err != nil {
		return nil, err
	}

	if _, err := s.chat.UnstarMessage(ctx, in.UserID, messageID); err != nil {
		return nil, err
	}
	return &StarMessageResult{
		ConversationID: conversationID.Hex(),
		MessageID:      messageID.Hex(),
		Starred:        false,
		UserID:         in.UserID.Hex(),
	}, nil
}

// ListStarredMessages returns the caller's personal starred messages (newest stars first).
// Messages hidden via delete-for-me are omitted. Delete-for-everyone appear as deleted.
func (s *Service) ListStarredMessages(ctx context.Context, in ListStarredMessagesInput) (*StarredMessageListResponse, error) {
	limit, offset, err := parsePagination(in.LimitRaw, in.OffsetRaw)
	if err != nil {
		return nil, err
	}

	var convFilter *bson.ObjectID
	if raw := in.ConversationID; raw != "" {
		oid, err := parseObjectID(raw, "conversation_id")
		if err != nil {
			return nil, err
		}
		conv, err := s.chat.FindConversationByID(ctx, oid)
		if err != nil {
			return nil, err
		}
		if _, err = s.authorizeConversationAccess(ctx, conv, in.UserID); err != nil {
			return nil, err
		}
		convFilter = &oid
	}

	stars, total, err := s.chat.ListStarredMessages(ctx, in.UserID, convFilter, limit, offset)
	if err != nil {
		return nil, err
	}
	if len(stars) == 0 {
		return &StarredMessageListResponse{Items: []StarredMessageItem{}, Total: total, Limit: limit, Offset: offset}, nil
	}

	messageIDs := make([]bson.ObjectID, 0, len(stars))
	for _, star := range stars {
		messageIDs = append(messageIDs, star.MessageID)
	}
	msgs, err := s.chat.FindMessagesByIDs(ctx, messageIDs)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]model.Message, len(msgs))
	senderIDs := make([]bson.ObjectID, 0, len(msgs))
	seenSender := map[string]struct{}{}
	for _, msg := range msgs {
		byID[msg.ID.Hex()] = msg
		key := msg.SenderID.Hex()
		if _, ok := seenSender[key]; ok {
			continue
		}
		seenSender[key] = struct{}{}
		senderIDs = append(senderIDs, msg.SenderID)
	}
	usersByID, err := s.usersByID(ctx, senderIDs)
	if err != nil {
		return nil, err
	}

	items := make([]StarredMessageItem, 0, len(stars))
	for _, star := range stars {
		msg, ok := byID[star.MessageID.Hex()]
		if !ok {
			continue
		}
		if messageHiddenForUser(msg, in.UserID) {
			continue
		}
		item := StarredMessageItem{
			MessageID:      msg.ID.Hex(),
			ConversationID: msg.ConversationID.Hex(),
			SenderID:       msg.SenderID.Hex(),
			MessageType:    msg.MessageType,
			Content:        msg.Content,
			StarredAt:      star.StarredAt,
			CreatedAt:      msg.CreatedAt,
		}
		if messageDeletedForEveryone(msg) {
			item.Deleted = true
			item.Content = ""
			item.MediaID = nil
			item.Filename = nil
		} else {
			if msg.MediaID != nil {
				item.MediaID = optionalString(msg.MediaID.Hex())
			}
			if msg.MessageType == model.MessageTypeContact && item.Content == "" {
				item.Content = contactPreviewLabel(msg.SharedContact)
			}
			if s.media != nil && msg.MediaID != nil {
				if media, mErr := s.media.FindByID(ctx, *msg.MediaID); mErr == nil && media != nil && media.OriginalFilename != "" {
					item.Filename = optionalString(media.OriginalFilename)
				}
			}
		}
		item.Sender = toMessageSender(msg.SenderID, usersByID[msg.SenderID.Hex()])
		items = append(items, item)
	}

	return &StarredMessageListResponse{
		Items:  items,
		Total:  total,
		Limit:  limit,
		Offset: offset,
	}, nil
}
