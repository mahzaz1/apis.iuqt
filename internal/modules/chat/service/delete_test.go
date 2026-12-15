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

type deleteChatStore struct {
	fakeChatStore
	messages   []model.Message
	deletedFor map[string][]bson.ObjectID // messageID hex -> user IDs
}

func (d *deleteChatStore) FindMessagesByIDs(ctx context.Context, ids []bson.ObjectID) ([]model.Message, error) {
	want := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		want[id.Hex()] = struct{}{}
	}
	out := make([]model.Message, 0, len(ids))
	for _, msg := range d.messages {
		if _, ok := want[msg.ID.Hex()]; ok {
			out = append(out, msg)
		}
	}
	return out, nil
}

func (d *deleteChatStore) MarkMessagesDeletedForUser(
	ctx context.Context,
	conversationID, userID bson.ObjectID,
	messageIDs []bson.ObjectID,
	deletedAt time.Time,
) error {
	if d.deletedFor == nil {
		d.deletedFor = map[string][]bson.ObjectID{}
	}
	for _, id := range messageIDs {
		key := id.Hex()
		for _, existing := range d.deletedFor[key] {
			if existing == userID {
				goto next
			}
		}
		d.deletedFor[key] = append(d.deletedFor[key], userID)
	next:
	}
	return nil
}

func (d *deleteChatStore) MarkMessagesDeletedForEveryone(
	ctx context.Context,
	conversationID, senderID bson.ObjectID,
	messageIDs []bson.ObjectID,
	deletedAt time.Time,
) error {
	want := make(map[string]struct{}, len(messageIDs))
	for _, id := range messageIDs {
		want[id.Hex()] = struct{}{}
	}
	at := deletedAt.UTC()
	for i := range d.messages {
		msg := &d.messages[i]
		if _, ok := want[msg.ID.Hex()]; !ok {
			continue
		}
		if msg.ConversationID != conversationID || msg.SenderID != senderID {
			continue
		}
		msg.Content = ""
		msg.MediaID = nil
		msg.DurationSeconds = nil
		msg.DeletedForEveryoneAt = &at
		msg.UpdatedAt = at
	}
	return nil
}

func (d *deleteChatStore) ListMessagesByConversationAfter(
	ctx context.Context,
	conversationID bson.ObjectID,
	viewerID bson.ObjectID,
	after *chatrepo.MessageCursor,
	limit int64,
) ([]model.Message, error) {
	out := make([]model.Message, 0)
	for _, msg := range d.messages {
		if msg.ConversationID != conversationID {
			continue
		}
		skip := false
		for _, uid := range d.deletedFor[msg.ID.Hex()] {
			if uid == viewerID {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		out = append(out, msg)
	}
	if int64(len(out)) > limit {
		out = out[:limit]
	}
	return out, nil
}

func TestDeleteMessagesForMeRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	svc := &Service{}
	_, err := svc.DeleteMessagesForMe(t.Context(), DeleteMessagesInput{
		UserID:         bson.NewObjectID(),
		ConversationID: "bad",
		MessageIDs:     []string{bson.NewObjectID().Hex()},
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for conversation id, got %v", err)
	}

	_, err = svc.DeleteMessagesForMe(t.Context(), DeleteMessagesInput{
		UserID:         bson.NewObjectID(),
		ConversationID: bson.NewObjectID().Hex(),
		MessageIDs:     nil,
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty message_ids, got %v", err)
	}

	tooMany := make([]string, maxDeleteMessageIDs+1)
	for i := range tooMany {
		tooMany[i] = bson.NewObjectID().Hex()
	}
	_, err = svc.DeleteMessagesForMe(t.Context(), DeleteMessagesInput{
		UserID:         bson.NewObjectID(),
		ConversationID: bson.NewObjectID().Hex(),
		MessageIDs:     tooMany,
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for too many ids, got %v", err)
	}
}

func TestDeleteMessagesForMeHidesOnlyForCaller(t *testing.T) {
	t.Parallel()

	userA := bson.NewObjectID()
	userB := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	msg1 := bson.NewObjectID()
	msg2 := bson.NewObjectID()
	now := time.Now().UTC()

	store := &deleteChatStore{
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
				ID:             msg1,
				ConversationID: conversationID,
				SenderID:       userA,
				ReceiverID:     userB,
				MessageType:    model.MessageTypeText,
				Content:        "hello",
				Status:         model.MessageStatusSent,
				CreatedAt:      now,
				UpdatedAt:      now,
			},
			{
				ID:             msg2,
				ConversationID: conversationID,
				SenderID:       userB,
				ReceiverID:     userA,
				MessageType:    model.MessageTypeText,
				Content:        "hi",
				Status:         model.MessageStatusSent,
				CreatedAt:      now.Add(time.Second),
				UpdatedAt:      now.Add(time.Second),
			},
		},
	}
	svc := newServiceWithDeps(store, nil)

	result, err := svc.DeleteMessagesForMe(t.Context(), DeleteMessagesInput{
		UserID:         userA,
		ConversationID: conversationID.Hex(),
		MessageIDs:     []string{msg1.Hex(), msg2.Hex()},
	})
	if err != nil {
		t.Fatalf("DeleteMessagesForMe: %v", err)
	}
	if len(result.MessageIDs) != 2 {
		t.Fatalf("expected 2 deleted ids, got %v", result.MessageIDs)
	}
	if len(store.deletedFor[msg1.Hex()]) != 1 || store.deletedFor[msg1.Hex()][0] != userA {
		t.Fatalf("msg1 should be deleted for userA only: %+v", store.deletedFor)
	}
	if len(store.deletedFor[msg2.Hex()]) != 1 || store.deletedFor[msg2.Hex()][0] != userA {
		t.Fatalf("msg2 should be deleted for userA only: %+v", store.deletedFor)
	}

	// User A history should be empty; user B still sees both.
	pageA, err := svc.ListMessageHistory(t.Context(), ListMessageHistoryInput{
		UserID:         userA,
		ConversationID: conversationID.Hex(),
		LimitRaw:       "20",
	})
	if err != nil {
		t.Fatalf("ListMessageHistory A: %v", err)
	}
	if len(pageA.Items) != 0 {
		t.Fatalf("expected userA to see 0 messages, got %d", len(pageA.Items))
	}

	pageB, err := svc.ListMessageHistory(t.Context(), ListMessageHistoryInput{
		UserID:         userB,
		ConversationID: conversationID.Hex(),
		LimitRaw:       "20",
	})
	if err != nil {
		t.Fatalf("ListMessageHistory B: %v", err)
	}
	if len(pageB.Items) != 2 {
		t.Fatalf("expected userB to see 2 messages, got %d", len(pageB.Items))
	}
}

func TestDeleteMessagesForMeIdempotentAndBatchSingle(t *testing.T) {
	t.Parallel()

	userA := bson.NewObjectID()
	userB := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	msgID := bson.NewObjectID()
	now := time.Now().UTC()

	store := &deleteChatStore{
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
			SenderID:       userB,
			ReceiverID:     userA,
			MessageType:    model.MessageTypeText,
			Content:        "once",
			Status:         model.MessageStatusSent,
			CreatedAt:      now,
			UpdatedAt:      now,
		}},
	}
	svc := newServiceWithDeps(store, nil)

	for i := 0; i < 2; i++ {
		result, err := svc.DeleteMessagesForMe(t.Context(), DeleteMessagesInput{
			UserID:         userA,
			ConversationID: conversationID.Hex(),
			MessageIDs:     []string{msgID.Hex()},
		})
		if err != nil {
			t.Fatalf("delete pass %d: %v", i, err)
		}
		if len(result.MessageIDs) != 1 || result.MessageIDs[0] != msgID.Hex() {
			t.Fatalf("unexpected result: %+v", result)
		}
	}
	if len(store.deletedFor[msgID.Hex()]) != 1 {
		t.Fatalf("idempotent delete should not duplicate deleted_for entries: %+v", store.deletedFor)
	}
}

func TestDeleteMessagesForMeRejectsWrongConversation(t *testing.T) {
	t.Parallel()

	userA := bson.NewObjectID()
	userB := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	otherConv := bson.NewObjectID()
	msgID := bson.NewObjectID()

	store := &deleteChatStore{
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
			ConversationID: otherConv,
			SenderID:       userA,
			ReceiverID:     userB,
			MessageType:    model.MessageTypeText,
			Content:        "elsewhere",
			Status:         model.MessageStatusSent,
		}},
	}
	svc := newServiceWithDeps(store, nil)

	_, err := svc.DeleteMessagesForMe(t.Context(), DeleteMessagesInput{
		UserID:         userA,
		ConversationID: conversationID.Hex(),
		MessageIDs:     []string{msgID.Hex()},
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for wrong conversation, got %v", err)
	}
}

func TestValidateMessagesForDelete(t *testing.T) {
	t.Parallel()

	conv := bson.NewObjectID()
	other := bson.NewObjectID()
	err := validateMessagesForDelete(conv, []model.Message{
		{ConversationID: conv},
		{ConversationID: other},
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestDeleteMessagesForEveryoneOnlyOwn(t *testing.T) {
	t.Parallel()

	userA := bson.NewObjectID()
	userB := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	ownMsg := bson.NewObjectID()
	peerMsg := bson.NewObjectID()
	now := time.Now().UTC()

	store := &deleteChatStore{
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
				ID:             ownMsg,
				ConversationID: conversationID,
				SenderID:       userA,
				ReceiverID:     userB,
				MessageType:    model.MessageTypeText,
				Content:        "mine",
				Status:         model.MessageStatusSent,
				CreatedAt:      now,
				UpdatedAt:      now,
			},
			{
				ID:             peerMsg,
				ConversationID: conversationID,
				SenderID:       userB,
				ReceiverID:     userA,
				MessageType:    model.MessageTypeText,
				Content:        "theirs",
				Status:         model.MessageStatusSent,
				CreatedAt:      now.Add(time.Second),
				UpdatedAt:      now.Add(time.Second),
			},
		},
	}
	svc := newServiceWithDeps(store, nil)

	_, err := svc.DeleteMessages(t.Context(), DeleteMessagesInput{
		UserID:         userA,
		ConversationID: conversationID.Hex(),
		MessageIDs:     []string{ownMsg.Hex(), peerMsg.Hex()},
		ForEveryone:    true,
	})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden when deleting peer message for everyone, got %v", err)
	}

	result, err := svc.DeleteMessages(t.Context(), DeleteMessagesInput{
		UserID:         userA,
		ConversationID: conversationID.Hex(),
		MessageIDs:     []string{ownMsg.Hex()},
		ForEveryone:    true,
	})
	if err != nil {
		t.Fatalf("DeleteMessages for everyone: %v", err)
	}
	if !result.ForEveryone || len(result.ParticipantIDs) != 2 {
		t.Fatalf("unexpected result: %+v", result)
	}

	pageB, err := svc.ListMessageHistory(t.Context(), ListMessageHistoryInput{
		UserID:         userB,
		ConversationID: conversationID.Hex(),
		LimitRaw:       "20",
	})
	if err != nil {
		t.Fatalf("ListMessageHistory B: %v", err)
	}
	if len(pageB.Items) != 2 {
		t.Fatalf("expected 2 messages (tombstone + peer), got %d", len(pageB.Items))
	}
	var tombstone *HistoryMessageItem
	for i := range pageB.Items {
		if pageB.Items[i].MessageID == ownMsg.Hex() {
			tombstone = &pageB.Items[i]
			break
		}
	}
	if tombstone == nil || !tombstone.Deleted || tombstone.Content != "" {
		t.Fatalf("expected redacted tombstone, got %+v", tombstone)
	}

	summary := toLastMessageSummary(&store.messages[0])
	if summary == nil || !summary.Deleted || summary.Content != "" {
		t.Fatalf("last message summary should be deleted: %+v", summary)
	}
}

func TestDeleteMessagesForEveryoneRejectsAfterFiveMinutes(t *testing.T) {
	t.Parallel()

	userA := bson.NewObjectID()
	userB := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	ownMsg := bson.NewObjectID()
	now := time.Now().UTC()

	store := &deleteChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID:           conversationID,
				Type:         model.ConversationTypePrivate,
				Participants: []bson.ObjectID{userA, userB},
			},
			friends: true,
		},
		messages: []model.Message{{
			ID:             ownMsg,
			ConversationID: conversationID,
			SenderID:       userA,
			ReceiverID:     userB,
			MessageType:    model.MessageTypeText,
			Content:        "too old",
			Status:         model.MessageStatusSent,
			CreatedAt:      now.Add(-6 * time.Minute),
			UpdatedAt:      now.Add(-6 * time.Minute),
		}},
	}
	svc := newServiceWithDeps(store, nil)

	_, err := svc.DeleteMessages(t.Context(), DeleteMessagesInput{
		UserID:         userA,
		ConversationID: conversationID.Hex(),
		MessageIDs:     []string{ownMsg.Hex()},
		ForEveryone:    true,
	})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden after 5 minutes, got %v", err)
	}
	if store.messages[0].DeletedForEveryoneAt != nil || store.messages[0].Content != "too old" {
		t.Fatalf("message should remain unchanged: %+v", store.messages[0])
	}

	// Delete for me still works after the window.
	_, err = svc.DeleteMessages(t.Context(), DeleteMessagesInput{
		UserID:         userA,
		ConversationID: conversationID.Hex(),
		MessageIDs:     []string{ownMsg.Hex()},
		ForEveryone:    false,
	})
	if err != nil {
		t.Fatalf("delete for me should still work: %v", err)
	}
}

func TestValidateMessagesWithinDeleteForEveryoneWindow(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	err := validateMessagesWithinDeleteForEveryoneWindow([]model.Message{
		{CreatedAt: now.Add(-4 * time.Minute)},
		{CreatedAt: now.Add(-6 * time.Minute)},
	}, now)
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden when any message is outside window, got %v", err)
	}

	if err := validateMessagesWithinDeleteForEveryoneWindow([]model.Message{
		{CreatedAt: now.Add(-4 * time.Minute)},
		{CreatedAt: now.Add(-30 * time.Second)},
	}, now); err != nil {
		t.Fatalf("expected within window: %v", err)
	}
}
