package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"apis.iuqt/internal/modules/chat/model"
	chatrepo "apis.iuqt/internal/modules/chat/repository"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type searchChatStore struct {
	fakeChatStore
	messages []model.Message
}

func (s *searchChatStore) SearchMessagesInConversation(
	ctx context.Context,
	conversationID bson.ObjectID,
	viewerID bson.ObjectID,
	query string,
	before *chatrepo.MessageCursor,
	limit int64,
) ([]model.Message, error) {
	q := strings.ToLower(query)
	out := make([]model.Message, 0)
	for _, msg := range s.messages {
		if msg.ConversationID != conversationID {
			continue
		}
		if msg.MessageType != model.MessageTypeText {
			continue
		}
		if messageDeletedFor(msg, viewerID) {
			continue
		}
		if !strings.Contains(strings.ToLower(msg.Content), q) {
			continue
		}
		if before != nil {
			if msg.CreatedAt.After(before.CreatedAt) {
				continue
			}
			if msg.CreatedAt.Equal(before.CreatedAt) && msg.ID.Hex() >= before.ID.Hex() {
				continue
			}
		}
		out = append(out, msg)
	}
	// Newest first.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	if int64(len(out)) > limit {
		out = out[:limit]
	}
	return out, nil
}

func TestNormalizeSearchQuery(t *testing.T) {
	t.Parallel()

	if _, err := normalizeSearchQuery("   "); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for blank q, got %v", err)
	}
	got, err := normalizeSearchQuery("  hello   world  ")
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello world" {
		t.Fatalf("got %q", got)
	}
	long := strings.Repeat("a", maxSearchQueryLength+1)
	if _, err := normalizeSearchQuery(long); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for long q, got %v", err)
	}
}

func TestSearchMessagesMatchesAndSkipsDeleted(t *testing.T) {
	t.Parallel()

	viewer := bson.NewObjectID()
	other := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	now := time.Now().UTC()

	keep := model.Message{
		ID:             bson.NewObjectID(),
		ConversationID: conversationID,
		SenderID:       other,
		MessageType:    model.MessageTypeText,
		Content:        "Hello from search",
		Status:         model.MessageStatusSent,
		CreatedAt:      now,
	}
	deleted := model.Message{
		ID:             bson.NewObjectID(),
		ConversationID: conversationID,
		SenderID:       other,
		MessageType:    model.MessageTypeText,
		Content:        "Hello deleted",
		DeletedFor:     []bson.ObjectID{viewer},
		Status:         model.MessageStatusSent,
		CreatedAt:      now.Add(-time.Minute),
	}
	image := model.Message{
		ID:             bson.NewObjectID(),
		ConversationID: conversationID,
		SenderID:       other,
		MessageType:    model.MessageTypeImage,
		Content:        "",
		Status:         model.MessageStatusSent,
		CreatedAt:      now.Add(-2 * time.Minute),
	}

	store := &searchChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID:           conversationID,
				Type:         model.ConversationTypePrivate,
				Participants: []bson.ObjectID{viewer, other},
			},
			friends: true,
		},
		messages: []model.Message{keep, deleted, image},
	}
	svc := New(store, nil, nil, nil, nil)

	got, err := svc.SearchMessages(t.Context(), SearchMessagesInput{
		UserID:         viewer,
		ConversationID: conversationID.Hex(),
		QueryRaw:       "hello",
		LimitRaw:       "20",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Query != "hello" {
		t.Fatalf("query=%q", got.Query)
	}
	if len(got.Items) != 1 || got.Items[0].MessageID != keep.ID.Hex() {
		t.Fatalf("unexpected items: %+v", got.Items)
	}
	if got.Items[0].Content != "Hello from search" {
		t.Fatalf("content=%q", got.Items[0].Content)
	}
}

func TestSearchMessagesRejectsInvalidConversation(t *testing.T) {
	t.Parallel()

	svc := New(&searchChatStore{}, nil, nil, nil, nil)
	_, err := svc.SearchMessages(t.Context(), SearchMessagesInput{
		UserID:         bson.NewObjectID(),
		ConversationID: "bad",
		QueryRaw:       "hi",
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestSearchMessagesForbiddenForStranger(t *testing.T) {
	t.Parallel()

	viewer := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	store := &searchChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID:           conversationID,
				Type:         model.ConversationTypePrivate,
				Participants: []bson.ObjectID{bson.NewObjectID(), bson.NewObjectID()},
			},
		},
	}
	svc := New(store, nil, nil, nil, nil)
	_, err := svc.SearchMessages(t.Context(), SearchMessagesInput{
		UserID:         viewer,
		ConversationID: conversationID.Hex(),
		QueryRaw:       "hi",
	})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}
