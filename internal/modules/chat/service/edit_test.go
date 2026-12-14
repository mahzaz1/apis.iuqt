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

type editChatStore struct {
	fakeChatStore
	messages []model.Message
}

func (e *editChatStore) FindMessagesByIDs(ctx context.Context, ids []bson.ObjectID) ([]model.Message, error) {
	want := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		want[id.Hex()] = struct{}{}
	}
	out := make([]model.Message, 0, len(ids))
	for _, msg := range e.messages {
		if _, ok := want[msg.ID.Hex()]; ok {
			out = append(out, msg)
		}
	}
	return out, nil
}

func (e *editChatStore) UpdateMessageContent(
	ctx context.Context,
	conversationID, messageID, senderID bson.ObjectID,
	content string,
	editedAt time.Time,
) (*model.Message, error) {
	for i := range e.messages {
		msg := &e.messages[i]
		if msg.ID != messageID || msg.ConversationID != conversationID || msg.SenderID != senderID {
			continue
		}
		if msg.MessageType != model.MessageTypeText || msg.DeletedForEveryoneAt != nil {
			return nil, chatrepo.ErrMessageNotFound
		}
		at := editedAt.UTC()
		msg.Content = content
		msg.EditedAt = &at
		msg.UpdatedAt = at
		cp := *msg
		return &cp, nil
	}
	return nil, chatrepo.ErrMessageNotFound
}

func TestEditMessageUpdatesOwnText(t *testing.T) {
	t.Parallel()

	userA := bson.NewObjectID()
	userB := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	msgID := bson.NewObjectID()
	now := time.Now().UTC()

	store := &editChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID:           conversationID,
				Type:         model.ConversationTypePrivate,
				Participants: []bson.ObjectID{userA, userB},
			},
			friends: true,
		},
		messages: []model.Message{{
			ID:             msgID,
			ConversationID: conversationID,
			SenderID:       userA,
			ReceiverID:     userB,
			MessageType:    model.MessageTypeText,
			Content:        "hello",
			Status:         model.MessageStatusSent,
			CreatedAt:      now,
			UpdatedAt:      now,
		}},
	}
	svc := newServiceWithDeps(store, nil)

	got, err := svc.EditMessage(t.Context(), EditMessageInput{
		SenderID:       userA,
		ConversationID: conversationID.Hex(),
		MessageID:      msgID.Hex(),
		Content:        "  hello edited  ",
	})
	if err != nil {
		t.Fatalf("EditMessage: %v", err)
	}
	if got.Content != "hello edited" || !got.Edited || got.EditedAt == nil {
		t.Fatalf("unexpected edited message: %+v", got.MessageResponse)
	}
	if len(got.ParticipantIDs) != 2 {
		t.Fatalf("expected 2 participants, got %v", got.ParticipantIDs)
	}
	if store.messages[0].Content != "hello edited" || store.messages[0].EditedAt == nil {
		t.Fatalf("store not updated: %+v", store.messages[0])
	}
}

func TestEditMessageRejectsPeerAndMedia(t *testing.T) {
	t.Parallel()

	userA := bson.NewObjectID()
	userB := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	peerMsg := bson.NewObjectID()
	mediaMsg := bson.NewObjectID()
	now := time.Now().UTC()
	mediaID := bson.NewObjectID()

	store := &editChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID:           conversationID,
				Type:         model.ConversationTypePrivate,
				Participants: []bson.ObjectID{userA, userB},
			},
			friends: true,
		},
		messages: []model.Message{
			{
				ID:             peerMsg,
				ConversationID: conversationID,
				SenderID:       userB,
				ReceiverID:     userA,
				MessageType:    model.MessageTypeText,
				Content:        "theirs",
				Status:         model.MessageStatusSent,
				CreatedAt:      now,
				UpdatedAt:      now,
			},
			{
				ID:             mediaMsg,
				ConversationID: conversationID,
				SenderID:       userA,
				ReceiverID:     userB,
				MessageType:    model.MessageTypeImage,
				MediaID:        &mediaID,
				Status:         model.MessageStatusSent,
				CreatedAt:      now,
				UpdatedAt:      now,
			},
		},
	}
	svc := newServiceWithDeps(store, nil)

	_, err := svc.EditMessage(t.Context(), EditMessageInput{
		SenderID:       userA,
		ConversationID: conversationID.Hex(),
		MessageID:      peerMsg.Hex(),
		Content:        "nope",
	})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for peer message, got %v", err)
	}

	_, err = svc.EditMessage(t.Context(), EditMessageInput{
		SenderID:       userA,
		ConversationID: conversationID.Hex(),
		MessageID:      mediaMsg.Hex(),
		Content:        "nope",
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for media message, got %v", err)
	}
}

func TestEditMessageRejectsAfterFiveMinutes(t *testing.T) {
	t.Parallel()

	userA := bson.NewObjectID()
	userB := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	msgID := bson.NewObjectID()
	created := time.Now().UTC().Add(-6 * time.Minute)

	store := &editChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID:           conversationID,
				Type:         model.ConversationTypePrivate,
				Participants: []bson.ObjectID{userA, userB},
			},
			friends: true,
		},
		messages: []model.Message{{
			ID:             msgID,
			ConversationID: conversationID,
			SenderID:       userA,
			ReceiverID:     userB,
			MessageType:    model.MessageTypeText,
			Content:        "old",
			Status:         model.MessageStatusSent,
			CreatedAt:      created,
			UpdatedAt:      created,
		}},
	}
	svc := newServiceWithDeps(store, nil)

	_, err := svc.EditMessage(t.Context(), EditMessageInput{
		SenderID:       userA,
		ConversationID: conversationID.Hex(),
		MessageID:      msgID.Hex(),
		Content:        "too late",
	})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden after edit window, got %v", err)
	}
}

func TestEditMessageRejectsDeletedForEveryone(t *testing.T) {
	t.Parallel()

	userA := bson.NewObjectID()
	userB := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	msgID := bson.NewObjectID()
	now := time.Now().UTC()

	store := &editChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID:           conversationID,
				Type:         model.ConversationTypePrivate,
				Participants: []bson.ObjectID{userA, userB},
			},
			friends: true,
		},
		messages: []model.Message{{
			ID:                   msgID,
			ConversationID:       conversationID,
			SenderID:             userA,
			ReceiverID:           userB,
			MessageType:          model.MessageTypeText,
			Content:              "",
			Status:               model.MessageStatusSent,
			DeletedForEveryoneAt: &now,
			CreatedAt:            now,
			UpdatedAt:            now,
		}},
	}
	svc := newServiceWithDeps(store, nil)

	_, err := svc.EditMessage(t.Context(), EditMessageInput{
		SenderID:       userA,
		ConversationID: conversationID.Hex(),
		MessageID:      msgID.Hex(),
		Content:        "revive",
	})
	if !errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("expected ErrMessageNotFound, got %v", err)
	}
}
