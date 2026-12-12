package service

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"apis.iuqt/internal/modules/chat/model"
	chatrepo "apis.iuqt/internal/modules/chat/repository"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type aroundChatStore struct {
	fakeChatStore
	messages []model.Message
}

func (a *aroundChatStore) FindMessagesByIDs(ctx context.Context, ids []bson.ObjectID) ([]model.Message, error) {
	want := map[string]struct{}{}
	for _, id := range ids {
		want[id.Hex()] = struct{}{}
	}
	out := make([]model.Message, 0, len(ids))
	for _, msg := range a.messages {
		if _, ok := want[msg.ID.Hex()]; ok {
			out = append(out, msg)
		}
	}
	return out, nil
}

func (a *aroundChatStore) ListMessagesByConversationBefore(
	ctx context.Context,
	conversationID bson.ObjectID,
	viewerID bson.ObjectID,
	before *chatrepo.MessageCursor,
	limit int64,
) ([]model.Message, error) {
	out := make([]model.Message, 0)
	for _, msg := range a.messages {
		if msg.ConversationID != conversationID {
			continue
		}
		if messageDeletedFor(msg, viewerID) {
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
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID.Hex() > out[j].ID.Hex()
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	if int64(len(out)) > limit {
		out = out[:limit]
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

func (a *aroundChatStore) ListMessagesByConversationAfter(
	ctx context.Context,
	conversationID bson.ObjectID,
	viewerID bson.ObjectID,
	after *chatrepo.MessageCursor,
	limit int64,
) ([]model.Message, error) {
	out := make([]model.Message, 0)
	for _, msg := range a.messages {
		if msg.ConversationID != conversationID {
			continue
		}
		if messageDeletedFor(msg, viewerID) {
			continue
		}
		if after != nil {
			if msg.CreatedAt.Before(after.CreatedAt) {
				continue
			}
			if msg.CreatedAt.Equal(after.CreatedAt) && msg.ID.Hex() <= after.ID.Hex() {
				continue
			}
		}
		out = append(out, msg)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID.Hex() < out[j].ID.Hex()
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	if int64(len(out)) > limit {
		out = out[:limit]
	}
	return out, nil
}

func TestListMessagesAroundReturnsWindowWithoutFullScan(t *testing.T) {
	t.Parallel()

	viewer := bson.NewObjectID()
	other := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	base := time.Now().UTC().Add(-time.Hour)

	msgs := make([]model.Message, 0, 20)
	for i := 0; i < 20; i++ {
		msgs = append(msgs, model.Message{
			ID:             bson.NewObjectID(),
			ConversationID: conversationID,
			SenderID:       other,
			MessageType:    model.MessageTypeText,
			Content:        "msg",
			Status:         model.MessageStatusSent,
			CreatedAt:      base.Add(time.Duration(i) * time.Minute),
		})
	}
	target := msgs[10]

	store := &aroundChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID:           conversationID,
				Type:         model.ConversationTypePrivate,
				Participants: []bson.ObjectID{viewer, other},
			},
			friends: true,
		},
		messages: msgs,
	}
	svc := New(store, nil, nil, nil, nil)

	got, err := svc.ListMessagesAround(t.Context(), ListMessagesAroundInput{
		UserID:         viewer,
		ConversationID: conversationID.Hex(),
		MessageID:      target.ID.Hex(),
		BeforeRaw:      "3",
		AfterRaw:       "2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.TargetMessageID != target.ID.Hex() {
		t.Fatalf("target=%s", got.TargetMessageID)
	}
	if len(got.Items) != 6 { // 3 before + target + 2 after
		t.Fatalf("len=%d items=%+v", len(got.Items), got.Items)
	}
	if got.Items[3].MessageID != target.ID.Hex() {
		t.Fatalf("expected target at index 3, got %s", got.Items[3].MessageID)
	}
	if !got.HasMoreBefore {
		t.Fatal("expected has_more_before")
	}
	if !got.HasMoreAfter {
		t.Fatal("expected has_more_after")
	}
	if got.BeforeCursor == nil || got.AfterCursor == nil {
		t.Fatal("expected before/after cursors")
	}
}

func TestListMessagesAroundNotFound(t *testing.T) {
	t.Parallel()

	viewer := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	store := &aroundChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID:           conversationID,
				Type:         model.ConversationTypePrivate,
				Participants: []bson.ObjectID{viewer, bson.NewObjectID()},
			},
			friends: true,
		},
	}
	svc := New(store, nil, nil, nil, nil)
	_, err := svc.ListMessagesAround(t.Context(), ListMessagesAroundInput{
		UserID:         viewer,
		ConversationID: conversationID.Hex(),
		MessageID:      bson.NewObjectID().Hex(),
	})
	if !errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("expected ErrMessageNotFound, got %v", err)
	}
}

func TestBuildMessageHistoryBeforePage(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	rows := make([]model.Message, 0, 5)
	for i := 0; i < 5; i++ {
		rows = append(rows, model.Message{
			ID:        bson.NewObjectID(),
			Content:   "x",
			CreatedAt: now.Add(time.Duration(i) * time.Minute),
		})
	}
	page := buildMessageHistoryBeforePage(rows, 3)
	if !page.HasMore || len(page.Items) != 3 {
		t.Fatalf("page=%+v", page)
	}
	if page.Items[0].MessageID != rows[2].ID.Hex() {
		t.Fatalf("expected oldest kept = rows[2], got %s", page.Items[0].MessageID)
	}
	if page.NextCursor == nil || *page.NextCursor != page.Items[0].Cursor {
		t.Fatalf("next_cursor should be oldest item cursor")
	}
}

func TestNormalizeHistoryDirection(t *testing.T) {
	t.Parallel()
	if d, err := normalizeHistoryDirection("LATEST"); err != nil || d != "latest" {
		t.Fatalf("got %q %v", d, err)
	}
	if _, err := normalizeHistoryDirection("sideways"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}
