package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"apis.iuqt/internal/modules/chat/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

const (
	maxPinnedMessagesPerConversation = 3
)

// Supported pin durations (WhatsApp-style).
const (
	PinDuration24h = "24h"
	PinDuration7d  = "7d"
	PinDuration30d = "30d"
)

// PinnedMessageItem is the API view of a conversation pin (shared by all participants).
type PinnedMessageItem struct {
	MessageID   string    `json:"message_id"`
	PinnedBy    string    `json:"pinned_by"`
	PinnedAt    time.Time `json:"pinned_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	MessageType string    `json:"message_type,omitempty"`
	Content     string    `json:"content,omitempty"`
	Deleted     bool      `json:"deleted"`
}

// PinMessageInput pins a message for everyone in the conversation.
type PinMessageInput struct {
	UserID         bson.ObjectID
	ConversationID string
	MessageID      string
	Duration       string
}

// UnpinMessageInput removes a pin; any participant may unpin.
type UnpinMessageInput struct {
	UserID         bson.ObjectID
	ConversationID string
	MessageID      string
}

// PinMessageResult is returned after pin / unpin (and for WS fanout).
type PinMessageResult struct {
	ConversationID string              `json:"conversation_id"`
	Pinned         *PinnedMessageItem  `json:"pinned,omitempty"`
	MessageID      string              `json:"message_id,omitempty"`
	MessageIDs     []string            `json:"message_ids,omitempty"` // multi-unpin (delete / sweep batches)
	Unpinned       bool                `json:"unpinned,omitempty"`
	Reason         string              `json:"reason,omitempty"` // "manual" | "expired" | "deleted"
	ParticipantIDs []string            `json:"-"`
	PinnedMessages []PinnedMessageItem `json:"pinned_messages"`
}

// PinMessage pins a message for all conversation participants with an expiry.
func (s *Service) PinMessage(ctx context.Context, in PinMessageInput) (*PinMessageResult, error) {
	conversationID, err := parseObjectID(in.ConversationID, "conversation_id")
	if err != nil {
		return nil, err
	}
	messageID, err := parseObjectID(in.MessageID, "message_id")
	if err != nil {
		return nil, err
	}
	expiresAt, err := parsePinDuration(in.Duration)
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
	if messageDeletedForEveryone(msg) {
		return nil, fmt.Errorf("%w: deleted messages cannot be pinned", ErrInvalidInput)
	}

	now := time.Now().UTC()
	pins := activePinnedMessages(conv.PinnedMessages, now)
	updated := false
	for i := range pins {
		if pins[i].MessageID == messageID {
			pins[i].PinnedBy = in.UserID
			pins[i].PinnedAt = now
			pins[i].ExpiresAt = expiresAt
			updated = true
			break
		}
	}
	if !updated {
		if len(pins) >= maxPinnedMessagesPerConversation {
			return nil, fmt.Errorf("%w: at most %d messages can be pinned", ErrInvalidInput, maxPinnedMessagesPerConversation)
		}
		pins = append(pins, model.PinnedMessage{
			MessageID: messageID,
			PinnedBy:  in.UserID,
			PinnedAt:  now,
			ExpiresAt: expiresAt,
		})
	}

	if err := s.chat.ReplacePinnedMessages(ctx, conversationID, pins); err != nil {
		return nil, err
	}

	items, err := s.buildPinnedMessageItems(ctx, pins)
	if err != nil {
		return nil, err
	}
	var pinned *PinnedMessageItem
	for i := range items {
		if items[i].MessageID == messageID.Hex() {
			pinned = &items[i]
			break
		}
	}
	return &PinMessageResult{
		ConversationID: conversationID.Hex(),
		Pinned:         pinned,
		MessageID:      messageID.Hex(),
		ParticipantIDs: participantIDStrings(conv),
		PinnedMessages: items,
	}, nil
}

// UnpinMessage removes a pin. Any conversation participant may unpin.
func (s *Service) UnpinMessage(ctx context.Context, in UnpinMessageInput) (*PinMessageResult, error) {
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

	now := time.Now().UTC()
	pins := activePinnedMessages(conv.PinnedMessages, now)
	kept := make([]model.PinnedMessage, 0, len(pins))
	found := false
	for _, pin := range pins {
		if pin.MessageID == messageID {
			found = true
			continue
		}
		kept = append(kept, pin)
	}
	if !found {
		// Idempotent: already unpinned / expired.
		items, err := s.buildPinnedMessageItems(ctx, kept)
		if err != nil {
			return nil, err
		}
		return &PinMessageResult{
			ConversationID: conversationID.Hex(),
			MessageID:      messageID.Hex(),
			Unpinned:       true,
			Reason:         "manual",
			ParticipantIDs: participantIDStrings(conv),
			PinnedMessages: items,
		}, nil
	}

	if err := s.chat.ReplacePinnedMessages(ctx, conversationID, kept); err != nil {
		return nil, err
	}
	items, err := s.buildPinnedMessageItems(ctx, kept)
	if err != nil {
		return nil, err
	}
	return &PinMessageResult{
		ConversationID: conversationID.Hex(),
		MessageID:      messageID.Hex(),
		Unpinned:       true,
		Reason:         "manual",
		ParticipantIDs: participantIDStrings(conv),
		PinnedMessages: items,
	}, nil
}

// ListPinnedMessages returns active pins for a conversation (and drops expired rows).
func (s *Service) ListPinnedMessages(ctx context.Context, userID bson.ObjectID, conversationIDRaw string) ([]PinnedMessageItem, error) {
	conversationID, err := parseObjectID(conversationIDRaw, "conversation_id")
	if err != nil {
		return nil, err
	}
	conv, err := s.chat.FindConversationByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if conv, err = s.authorizeConversationAccess(ctx, conv, userID); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	pins := activePinnedMessages(conv.PinnedMessages, now)
	if len(pins) != len(conv.PinnedMessages) {
		_ = s.chat.ReplacePinnedMessages(ctx, conversationID, pins)
	}
	return s.buildPinnedMessageItems(ctx, pins)
}

// SweepExpiredPins removes expired pins and returns fanout payloads.
func (s *Service) SweepExpiredPins(ctx context.Context) ([]PinMessageResult, error) {
	removals, err := s.chat.SweepExpiredPinnedMessages(ctx, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	out := make([]PinMessageResult, 0, len(removals))
	for _, rem := range removals {
		participants := make([]string, 0, len(rem.Participants))
		for _, id := range rem.Participants {
			participants = append(participants, id.Hex())
		}
		out = append(out, PinMessageResult{
			ConversationID: rem.ConversationID.Hex(),
			MessageID:      rem.MessageID.Hex(),
			Unpinned:       true,
			Reason:         "expired",
			ParticipantIDs: participants,
		})
	}
	return out, nil
}

// dropPinsForDeletedMessages removes pins when messages are deleted for everyone.
func (s *Service) dropPinsForDeletedMessages(ctx context.Context, conv *model.Conversation, messageIDs []bson.ObjectID) (*PinMessageResult, error) {
	if conv == nil || len(messageIDs) == 0 || len(conv.PinnedMessages) == 0 {
		return nil, nil
	}
	drop := make(map[string]struct{}, len(messageIDs))
	for _, id := range messageIDs {
		drop[id.Hex()] = struct{}{}
	}
	now := time.Now().UTC()
	kept := make([]model.PinnedMessage, 0, len(conv.PinnedMessages))
	removed := make([]string, 0)
	for _, pin := range activePinnedMessages(conv.PinnedMessages, now) {
		if _, ok := drop[pin.MessageID.Hex()]; ok {
			removed = append(removed, pin.MessageID.Hex())
			continue
		}
		kept = append(kept, pin)
	}
	if len(removed) == 0 {
		return nil, nil
	}
	if err := s.chat.ReplacePinnedMessages(ctx, conv.ID, kept); err != nil {
		return nil, err
	}
	items, err := s.buildPinnedMessageItems(ctx, kept)
	if err != nil {
		return nil, err
	}
	msgID := ""
	if len(removed) > 0 {
		msgID = removed[0]
	}
	return &PinMessageResult{
		ConversationID: conv.ID.Hex(),
		MessageID:      msgID,
		MessageIDs:     removed,
		Unpinned:       true,
		Reason:         "deleted",
		ParticipantIDs: participantIDStrings(conv),
		PinnedMessages: items,
	}, nil
}

func parsePinDuration(raw string) (time.Time, error) {
	switch strings.TrimSpace(strings.ToLower(raw)) {
	case PinDuration24h, "24hours", "1d":
		return time.Now().UTC().Add(24 * time.Hour), nil
	case PinDuration7d, "7days":
		return time.Now().UTC().Add(7 * 24 * time.Hour), nil
	case PinDuration30d, "30days":
		return time.Now().UTC().Add(30 * 24 * time.Hour), nil
	case "":
		return time.Time{}, fmt.Errorf("%w: duration is required (24h, 7d, or 30d)", ErrInvalidInput)
	default:
		return time.Time{}, fmt.Errorf("%w: duration must be 24h, 7d, or 30d", ErrInvalidInput)
	}
}

func activePinnedMessages(pins []model.PinnedMessage, now time.Time) []model.PinnedMessage {
	now = now.UTC()
	out := make([]model.PinnedMessage, 0, len(pins))
	for _, pin := range pins {
		if pin.ExpiresAt.UTC().After(now) {
			out = append(out, pin)
		}
	}
	return out
}

func participantIDStrings(conv *model.Conversation) []string {
	if conv == nil {
		return nil
	}
	out := make([]string, 0, len(conv.Participants))
	for _, id := range conv.Participants {
		out = append(out, id.Hex())
	}
	return out
}

func (s *Service) buildPinnedMessageItems(ctx context.Context, pins []model.PinnedMessage) ([]PinnedMessageItem, error) {
	if len(pins) == 0 {
		return []PinnedMessageItem{}, nil
	}
	ids := make([]bson.ObjectID, 0, len(pins))
	for _, pin := range pins {
		ids = append(ids, pin.MessageID)
	}
	msgs, err := s.chat.FindMessagesByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]model.Message, len(msgs))
	for _, msg := range msgs {
		byID[msg.ID.Hex()] = msg
	}
	items := make([]PinnedMessageItem, 0, len(pins))
	for _, pin := range pins {
		item := PinnedMessageItem{
			MessageID: pin.MessageID.Hex(),
			PinnedBy:  pin.PinnedBy.Hex(),
			PinnedAt:  pin.PinnedAt.UTC(),
			ExpiresAt: pin.ExpiresAt.UTC(),
		}
		if msg, ok := byID[pin.MessageID.Hex()]; ok {
			item.MessageType = msg.MessageType
			item.Deleted = messageDeletedForEveryone(msg)
			if !item.Deleted {
				item.Content = msg.Content
				if msg.MessageType == model.MessageTypeImage {
					item.Content = "Photo"
				} else if msg.MessageType == model.MessageTypeVideo {
					item.Content = "Video"
				} else if msg.MessageType == model.MessageTypeAudio {
					item.Content = "Voice message"
				} else if msg.MessageType == model.MessageTypeDocument {
					item.Content = "Document"
				} else if msg.MessageType == model.MessageTypeContact {
					item.Content = contactPreviewLabel(msg.SharedContact)
				}
			}
		} else {
			item.Deleted = true
		}
		items = append(items, item)
	}
	return items, nil
}
