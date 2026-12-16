package service

import (
	"errors"
	"testing"
	"time"

	"apis.iuqt/internal/modules/chat/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestAuthorizeSendableSelfConversation(t *testing.T) {
	t.Parallel()

	owner := bson.NewObjectID()
	conv := &model.Conversation{
		ID:           bson.NewObjectID(),
		Type:         model.ConversationTypeSelf,
		Participants: []bson.ObjectID{owner},
	}
	if err := authorizeSendableConversation(conv, owner); err != nil {
		t.Fatalf("owner should be able to send: %v", err)
	}
	if err := authorizeSendableConversation(conv, bson.NewObjectID()); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for outsider, got %v", err)
	}
}

func TestPersistSelfMessageSkipsFriendship(t *testing.T) {
	t.Parallel()

	owner := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	store := &fakeChatStore{
		conv: &model.Conversation{
			ID:           conversationID,
			Type:         model.ConversationTypeSelf,
			Participants: []bson.ObjectID{owner},
		},
		friends: false,
	}
	svc := newServiceWithDeps(store, nil)

	now := time.Now().UTC()
	saved, err := svc.persistMessage(t.Context(), store.conv, &model.Message{
		ConversationID: conversationID,
		SenderID:       owner,
		MessageType:    model.MessageTypeText,
		Content:        "note to self",
		Status:         model.MessageStatusSent,
		CreatedAt:      now,
		UpdatedAt:      now,
	})
	if err != nil {
		t.Fatalf("persistMessage: %v", err)
	}
	if saved == nil || saved.Content != "note to self" {
		t.Fatalf("unexpected saved message: %+v", saved)
	}
	if !saved.ReceiverID.IsZero() {
		t.Fatalf("self messages must omit receiver_id, got %s", saved.ReceiverID.Hex())
	}
	if store.lastMessage.IsZero() {
		t.Fatal("expected last_message_at update")
	}
}

func TestSendTextToSelfConversation(t *testing.T) {
	t.Parallel()

	owner := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	store := &fakeChatStore{
		conv: &model.Conversation{
			ID:           conversationID,
			Type:         model.ConversationTypeSelf,
			Participants: []bson.ObjectID{owner},
		},
	}
	svc := newServiceWithDeps(store, nil)

	got, err := svc.SendTextMessage(t.Context(), SendTextInput{
		SenderID:       owner,
		ConversationID: conversationID.Hex(),
		Content:        "hello notes",
	})
	if err != nil {
		t.Fatalf("SendTextMessage: %v", err)
	}
	if got.Content != "hello notes" || got.ReceiverID != "" {
		t.Fatalf("unexpected response: %+v", got)
	}
}
