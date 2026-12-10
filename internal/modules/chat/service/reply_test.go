package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"apis.iuqt/internal/modules/chat/model"
	chatrepo "apis.iuqt/internal/modules/chat/repository"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type replyChatStore struct {
	fakeChatStore
	messages []model.Message
}

func (r *replyChatStore) FindMessagesByIDs(ctx context.Context, ids []bson.ObjectID) ([]model.Message, error) {
	want := map[string]struct{}{}
	for _, id := range ids {
		want[id.Hex()] = struct{}{}
	}
	out := make([]model.Message, 0, len(ids))
	for _, msg := range r.messages {
		if _, ok := want[msg.ID.Hex()]; ok {
			out = append(out, msg)
		}
	}
	return out, nil
}

func (r *replyChatStore) SaveMessage(ctx context.Context, msg *model.Message) (*model.Message, error) {
	cp := *msg
	if cp.ID.IsZero() {
		cp.ID = bson.NewObjectID()
	}
	r.messages = append(r.messages, cp)
	r.saved = &cp
	return &cp, nil
}

func (r *replyChatStore) ListMessagesByConversationAfter(
	ctx context.Context,
	conversationID bson.ObjectID,
	viewerID bson.ObjectID,
	after *chatrepo.MessageCursor,
	limit int64,
) ([]model.Message, error) {
	out := make([]model.Message, 0)
	for _, msg := range r.messages {
		if msg.ConversationID != conversationID {
			continue
		}
		if messageDeletedFor(msg, viewerID) {
			continue
		}
		out = append(out, msg)
	}
	if int64(len(out)) > limit {
		out = out[:limit]
	}
	return out, nil
}

func TestSendTextMessageWithReply(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	peer := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	originalID := bson.NewObjectID()
	now := time.Now().UTC()

	store := &replyChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID:           conversationID,
				Type:         model.ConversationTypePrivate,
				Participants: []bson.ObjectID{sender, peer},
			},
			friends: true,
		},
		messages: []model.Message{{
			ID:             originalID,
			ConversationID: conversationID,
			SenderID:       peer,
			ReceiverID:     sender,
			MessageType:    model.MessageTypeText,
			Content:        "hello from peer",
			Status:         model.MessageStatusSent,
			CreatedAt:      now,
			UpdatedAt:      now,
		}},
	}
	svc := newServiceWithDeps(store, nil)

	got, err := svc.SendTextMessage(t.Context(), SendTextInput{
		SenderID:         sender,
		ConversationID:   conversationID.Hex(),
		Content:          "replying",
		ReplyToMessageID: originalID.Hex(),
	})
	if err != nil {
		t.Fatalf("SendTextMessage: %v", err)
	}
	if got.ReplyToMessageID == nil || *got.ReplyToMessageID != originalID.Hex() {
		t.Fatalf("expected reply_to_message_id, got %+v", got.ReplyToMessageID)
	}
	if got.ReplyTo == nil || got.ReplyTo.Content != "hello from peer" {
		t.Fatalf("expected reply preview, got %+v", got.ReplyTo)
	}
	if store.saved == nil || store.saved.ReplyToMessageID == nil || *store.saved.ReplyToMessageID != originalID {
		t.Fatalf("reply not persisted: %+v", store.saved)
	}
}

func TestSendTextMessageReplyRejectsOtherConversation(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	peer := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	otherConv := bson.NewObjectID()
	originalID := bson.NewObjectID()

	store := &replyChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID:           conversationID,
				Type:         model.ConversationTypePrivate,
				Participants: []bson.ObjectID{sender, peer},
			},
			friends: true,
		},
		messages: []model.Message{{
			ID:             originalID,
			ConversationID: otherConv,
			SenderID:       peer,
			MessageType:    model.MessageTypeText,
			Content:        "elsewhere",
			Status:         model.MessageStatusSent,
		}},
	}
	svc := newServiceWithDeps(store, nil)
	_, err := svc.SendTextMessage(t.Context(), SendTextInput{
		SenderID:         sender,
		ConversationID:   conversationID.Hex(),
		Content:          "nope",
		ReplyToMessageID: originalID.Hex(),
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestSendTextMessageReplyRejectsHiddenForSender(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	peer := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	originalID := bson.NewObjectID()

	store := &replyChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID:           conversationID,
				Type:         model.ConversationTypePrivate,
				Participants: []bson.ObjectID{sender, peer},
			},
			friends: true,
		},
		messages: []model.Message{{
			ID:             originalID,
			ConversationID: conversationID,
			SenderID:       peer,
			ReceiverID:     sender,
			MessageType:    model.MessageTypeText,
			Content:        "gone for me",
			Status:         model.MessageStatusSent,
			DeletedFor:     []bson.ObjectID{sender},
		}},
	}
	svc := newServiceWithDeps(store, nil)
	_, err := svc.SendTextMessage(t.Context(), SendTextInput{
		SenderID:         sender,
		ConversationID:   conversationID.Hex(),
		Content:          "nope",
		ReplyToMessageID: originalID.Hex(),
	})
	if !errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("expected ErrMessageNotFound, got %v", err)
	}
}

func TestTruncateReplyContent(t *testing.T) {
	t.Parallel()
	if got := truncateReplyContent("short"); got != "short" {
		t.Fatalf("unexpected: %q", got)
	}
	long := ""
	for i := 0; i < 250; i++ {
		long += "a"
	}
	got := truncateReplyContent(long)
	if len([]rune(got)) != 201 { // 200 + ellipsis
		t.Fatalf("expected truncated length, got %d (%q)", len([]rune(got)), got)
	}
}
