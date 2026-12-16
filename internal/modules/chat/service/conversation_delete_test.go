package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"apis.iuqt/internal/modules/chat/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type conversationDeleteStore struct {
	fakeChatStore
	hidden     map[string]map[string]struct{} // conv -> user
	allDeleted map[string]map[string]struct{} // conv -> user
}

func (s *conversationDeleteStore) HideConversationForUser(ctx context.Context, conversationID, userID bson.ObjectID) error {
	if s.hidden == nil {
		s.hidden = map[string]map[string]struct{}{}
	}
	key := conversationID.Hex()
	if s.hidden[key] == nil {
		s.hidden[key] = map[string]struct{}{}
	}
	s.hidden[key][userID.Hex()] = struct{}{}
	return nil
}

func (s *conversationDeleteStore) MarkAllMessagesDeletedForUser(ctx context.Context, conversationID, userID bson.ObjectID, deletedAt time.Time) error {
	if s.allDeleted == nil {
		s.allDeleted = map[string]map[string]struct{}{}
	}
	key := conversationID.Hex()
	if s.allDeleted[key] == nil {
		s.allDeleted[key] = map[string]struct{}{}
	}
	s.allDeleted[key][userID.Hex()] = struct{}{}
	return nil
}

func (s *conversationDeleteStore) ClearConversationHiddenForUsers(ctx context.Context, conversationID bson.ObjectID, userIDs []bson.ObjectID) error {
	if s.hidden == nil {
		return nil
	}
	key := conversationID.Hex()
	for _, id := range userIDs {
		delete(s.hidden[key], id.Hex())
	}
	return nil
}

func TestDeleteConversationForMeRejectsInvalidID(t *testing.T) {
	t.Parallel()
	svc := &Service{}
	_, err := svc.DeleteConversationForMe(t.Context(), bson.NewObjectID(), "bad")
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestDeleteConversationForMeHidesOnlyForCaller(t *testing.T) {
	t.Parallel()

	userA := bson.NewObjectID()
	userB := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	store := &conversationDeleteStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID:           conversationID,
				Type:         model.ConversationTypePrivate,
				Participants: []bson.ObjectID{userA, userB},
			},
			friends: true,
		},
	}
	svc := newServiceWithDeps(store, nil)

	result, err := svc.DeleteConversationForMe(t.Context(), userA, conversationID.Hex())
	if err != nil {
		t.Fatalf("DeleteConversationForMe: %v", err)
	}
	if result.ConversationID != conversationID.Hex() || result.UserID != userA.Hex() {
		t.Fatalf("unexpected result: %+v", result)
	}
	if _, ok := store.hidden[conversationID.Hex()][userA.Hex()]; !ok {
		t.Fatal("expected conversation hidden for userA")
	}
	if _, ok := store.hidden[conversationID.Hex()][userB.Hex()]; ok {
		t.Fatal("conversation must not be hidden for userB")
	}
	if _, ok := store.allDeleted[conversationID.Hex()][userA.Hex()]; !ok {
		t.Fatal("expected all messages marked deleted for userA")
	}
	if _, ok := store.allDeleted[conversationID.Hex()][userB.Hex()]; ok {
		t.Fatal("messages must not be deleted for userB")
	}
}

func TestDeleteConversationForMeForbiddenForNonParticipant(t *testing.T) {
	t.Parallel()

	conversationID := bson.NewObjectID()
	store := &conversationDeleteStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID:           conversationID,
				Type:         model.ConversationTypePrivate,
				Participants: []bson.ObjectID{bson.NewObjectID(), bson.NewObjectID()},
			},
		},
	}
	svc := newServiceWithDeps(store, nil)
	_, err := svc.DeleteConversationForMe(t.Context(), bson.NewObjectID(), conversationID.Hex())
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestDeleteSelfConversationClearsMessagesButDoesNotHide(t *testing.T) {
	t.Parallel()

	userID := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	store := &conversationDeleteStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID:           conversationID,
				Type:         model.ConversationTypeSelf,
				Participants: []bson.ObjectID{userID},
			},
		},
	}
	svc := newServiceWithDeps(store, nil)

	result, err := svc.DeleteConversationForMe(t.Context(), userID, conversationID.Hex())
	if err != nil {
		t.Fatalf("DeleteConversationForMe: %v", err)
	}
	if result.ConversationID != conversationID.Hex() {
		t.Fatalf("unexpected result: %+v", result)
	}
	if _, ok := store.allDeleted[conversationID.Hex()][userID.Hex()]; !ok {
		t.Fatal("expected all messages marked deleted for owner")
	}
	if len(store.hidden[conversationID.Hex()]) > 0 {
		t.Fatal("self conversation must not be hidden from inbox")
	}
}
