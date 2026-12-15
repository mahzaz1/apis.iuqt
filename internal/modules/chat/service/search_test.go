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
	filter chatrepo.MessageSearchFilter,
) ([]model.Message, error) {
	q := strings.ToLower(strings.TrimSpace(filter.Query))
	out := make([]model.Message, 0)
	for _, msg := range s.messages {
		if msg.ConversationID != conversationID {
			continue
		}
		if messageDeletedFor(msg, viewerID) || messageDeletedForEveryone(msg) {
			continue
		}
		if q != "" {
			if msg.MessageType != model.MessageTypeText {
				continue
			}
			if !strings.Contains(strings.ToLower(msg.Content), q) {
				continue
			}
		}
		if filter.From != nil && msg.CreatedAt.Before(filter.From.UTC()) {
			continue
		}
		if filter.ToExclusive != nil && !msg.CreatedAt.Before(filter.ToExclusive.UTC()) {
			continue
		}
		if filter.Before != nil {
			if msg.CreatedAt.After(filter.Before.CreatedAt) {
				continue
			}
			if msg.CreatedAt.Equal(filter.Before.CreatedAt) && msg.ID.Hex() >= filter.Before.ID.Hex() {
				continue
			}
		}
		out = append(out, msg)
	}
	// Newest first.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	if int64(len(out)) > filter.Limit {
		out = out[:filter.Limit]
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

func TestSearchMessagesByDateOnly(t *testing.T) {
	t.Parallel()

	viewer := bson.NewObjectID()
	other := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	// Local day 2026-12-15 in UTC+5 → [2026-12-14 19:00 UTC, 2026-12-15 19:00 UTC)
	inDay := time.Date(2026, 12, 15, 8, 0, 0, 0, time.FixedZone("PKT", 5*3600)).UTC()
	outDay := time.Date(2026, 12, 14, 10, 0, 0, 0, time.FixedZone("PKT", 5*3600)).UTC()
	mediaID := bson.NewObjectID()

	keepText := model.Message{
		ID: bson.NewObjectID(), ConversationID: conversationID, SenderID: other,
		MessageType: model.MessageTypeText, Content: "on that day",
		Status: model.MessageStatusSent, CreatedAt: inDay,
	}
	keepImage := model.Message{
		ID: bson.NewObjectID(), ConversationID: conversationID, SenderID: other,
		MessageType: model.MessageTypeImage, MediaID: &mediaID,
		Status: model.MessageStatusSent, CreatedAt: inDay.Add(time.Minute),
	}
	otherDay := model.Message{
		ID: bson.NewObjectID(), ConversationID: conversationID, SenderID: other,
		MessageType: model.MessageTypeText, Content: "other day",
		Status: model.MessageStatusSent, CreatedAt: outDay,
	}

	store := &searchChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID: conversationID, Type: model.ConversationTypePrivate,
				Participants: []bson.ObjectID{viewer, other},
			},
		},
		messages: []model.Message{keepText, keepImage, otherDay},
	}
	svc := New(store, nil, nil, nil, nil)

	got, err := svc.SearchMessages(t.Context(), SearchMessagesInput{
		UserID:             viewer,
		ConversationID:     conversationID.Hex(),
		DateRaw:            "2026-12-15",
		TzOffsetMinutesRaw: "300",
		LimitRaw:           "20",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Date == nil || *got.Date != "2026-12-15" {
		t.Fatalf("date meta=%v", got.Date)
	}
	if len(got.Items) != 2 {
		t.Fatalf("expected 2 items on that day, got %+v", got.Items)
	}
}

func TestSearchMessagesTextWithinDate(t *testing.T) {
	t.Parallel()

	viewer := bson.NewObjectID()
	other := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	day := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	match := model.Message{
		ID: bson.NewObjectID(), ConversationID: conversationID, SenderID: other,
		MessageType: model.MessageTypeText, Content: "hello today",
		Status: model.MessageStatusSent, CreatedAt: day,
	}
	wrongText := model.Message{
		ID: bson.NewObjectID(), ConversationID: conversationID, SenderID: other,
		MessageType: model.MessageTypeText, Content: "bye today",
		Status: model.MessageStatusSent, CreatedAt: day.Add(time.Minute),
	}
	wrongDay := model.Message{
		ID: bson.NewObjectID(), ConversationID: conversationID, SenderID: other,
		MessageType: model.MessageTypeText, Content: "hello yesterday",
		Status: model.MessageStatusSent, CreatedAt: day.Add(-24 * time.Hour),
	}
	store := &searchChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID: conversationID, Type: model.ConversationTypePrivate,
				Participants: []bson.ObjectID{viewer, other},
			},
		},
		messages: []model.Message{match, wrongText, wrongDay},
	}
	svc := New(store, nil, nil, nil, nil)

	got, err := svc.SearchMessages(t.Context(), SearchMessagesInput{
		UserID: viewer, ConversationID: conversationID.Hex(),
		QueryRaw: "hello", DateRaw: "2026-12-15",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 1 || got.Items[0].MessageID != match.ID.Hex() {
		t.Fatalf("items=%+v", got.Items)
	}
}

func TestSearchMessagesRequiresQueryOrDate(t *testing.T) {
	t.Parallel()
	svc := New(&searchChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID: bson.NewObjectID(), Type: model.ConversationTypePrivate,
				Participants: []bson.ObjectID{bson.NewObjectID(), bson.NewObjectID()},
			},
		},
	}, nil, nil, nil, nil)
	_, err := svc.SearchMessages(t.Context(), SearchMessagesInput{
		UserID: bson.NewObjectID(), ConversationID: bson.NewObjectID().Hex(),
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestParseSearchDateWindow(t *testing.T) {
	t.Parallel()
	from, to, meta, err := parseSearchDateWindow(SearchMessagesInput{
		DateRaw: "2026-12-15", TzOffsetMinutesRaw: "300",
	})
	if err != nil {
		t.Fatal(err)
	}
	if meta.Date == nil || *meta.Date != "2026-12-15" {
		t.Fatalf("meta=%+v", meta)
	}
	wantFrom := time.Date(2026, 12, 14, 19, 0, 0, 0, time.UTC)
	wantTo := time.Date(2026, 12, 15, 19, 0, 0, 0, time.UTC)
	if !from.Equal(wantFrom) || !to.Equal(wantTo) {
		t.Fatalf("from=%v to=%v", from.UTC(), to.UTC())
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
