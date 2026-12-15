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

type forwardChatStore struct {
	deleteChatStore
}

func (f *forwardChatStore) SaveMessage(ctx context.Context, msg *model.Message) (*model.Message, error) {
	cp := *msg
	if cp.ID.IsZero() {
		cp.ID = bson.NewObjectID()
	}
	f.saved = &cp
	f.messages = append(f.messages, cp)
	return &cp, nil
}

func (f *forwardChatStore) CreatePrivateConversation(ctx context.Context, userA, userB bson.ObjectID) (*model.Conversation, bool, error) {
	return nil, false, chatrepo.ErrNotFriends
}

func TestForwardMessagesCopiesWithForwardedFlag(t *testing.T) {
	t.Parallel()

	userA := bson.NewObjectID()
	userB := bson.NewObjectID()
	userC := bson.NewObjectID()
	sourceID := bson.NewObjectID()
	targetID := bson.NewObjectID()
	msg1 := bson.NewObjectID()
	msg2 := bson.NewObjectID()
	now := time.Now().UTC()

	source := &model.Conversation{
		ID:           sourceID,
		Type:         model.ConversationTypePrivate,
		Participants: []bson.ObjectID{userA, userB},
	}
	target := &model.Conversation{
		ID:           targetID,
		Type:         model.ConversationTypePrivate,
		Participants: []bson.ObjectID{userA, userC},
	}

	store := &forwardChatStore{
		deleteChatStore: deleteChatStore{
			fakeChatStore: fakeChatStore{
				conv:    source,
				friends: true,
			},
			messages: []model.Message{
				{
					ID: msg1, ConversationID: sourceID, SenderID: userB, ReceiverID: userA,
					MessageType: model.MessageTypeText, Content: "one", Status: model.MessageStatusSent,
					CreatedAt: now, UpdatedAt: now,
				},
				{
					ID: msg2, ConversationID: sourceID, SenderID: userA, ReceiverID: userB,
					MessageType: model.MessageTypeText, Content: "two", Status: model.MessageStatusSent,
					CreatedAt: now.Add(time.Second), UpdatedAt: now.Add(time.Second),
				},
			},
		},
	}
	// FindConversationByID must return the right conv for source then target.
	origFind := store.fakeChatStore.FindConversationByID
	_ = origFind
	store.fakeChatStore.conv = source

	svc := newServiceWithDeps(store, nil)

	// Swap conv on Find by wrapping — use a map-backed finder instead.
	finder := &forwardMultiConvStore{
		forwardChatStore: *store,
		byID: map[string]*model.Conversation{
			sourceID.Hex(): source,
			targetID.Hex(): target,
		},
	}
	svc = newServiceWithDeps(finder, nil)

	result, err := svc.ForwardMessages(t.Context(), ForwardMessagesInput{
		UserID:                userA,
		SourceConversationID:  sourceID.Hex(),
		MessageIDs:            []string{msg2.Hex(), msg1.Hex()},
		TargetConversationIDs: []string{targetID.Hex()},
	})
	if err != nil {
		t.Fatalf("ForwardMessages: %v", err)
	}
	if len(result.Targets) != 1 || len(result.Targets[0].Messages) != 2 {
		t.Fatalf("unexpected result: %+v", result)
	}
	first := result.Targets[0].Messages[0]
	second := result.Targets[0].Messages[1]
	if first.Content != "one" || second.Content != "two" {
		t.Fatalf("expected chronological order one,two got %q,%q", first.Content, second.Content)
	}
	if !first.Forwarded || first.ForwardedManyTimes {
		t.Fatalf("expected forwarded label: %+v", first)
	}
	if first.ReplyToMessageID != nil {
		t.Fatal("forward should not keep reply quote")
	}
}

func TestForwardMessagesRejectsDeletedAndRequiresTargets(t *testing.T) {
	t.Parallel()

	userA := bson.NewObjectID()
	userB := bson.NewObjectID()
	sourceID := bson.NewObjectID()
	msgID := bson.NewObjectID()
	now := time.Now().UTC()
	deletedAt := now

	store := &forwardMultiConvStore{
		forwardChatStore: forwardChatStore{deleteChatStore: deleteChatStore{
			fakeChatStore: fakeChatStore{
				conv: &model.Conversation{
					ID: sourceID, Type: model.ConversationTypePrivate,
					Participants: []bson.ObjectID{userA, userB},
				},
				friends: true,
			},
			messages: []model.Message{{
				ID: msgID, ConversationID: sourceID, SenderID: userA, ReceiverID: userB,
				MessageType: model.MessageTypeText, Content: "", Status: model.MessageStatusSent,
				DeletedForEveryoneAt: &deletedAt, CreatedAt: now, UpdatedAt: now,
			}},
		}},
		byID: map[string]*model.Conversation{
			sourceID.Hex(): {
				ID: sourceID, Type: model.ConversationTypePrivate,
				Participants: []bson.ObjectID{userA, userB},
			},
		},
	}
	svc := newServiceWithDeps(store, nil)

	_, err := svc.ForwardMessages(t.Context(), ForwardMessagesInput{
		UserID: userA, SourceConversationID: sourceID.Hex(),
		MessageIDs: []string{msgID.Hex()}, TargetConversationIDs: []string{sourceID.Hex()},
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for deleted, got %v", err)
	}

	_, err = svc.ForwardMessages(t.Context(), ForwardMessagesInput{
		UserID: userA, SourceConversationID: sourceID.Hex(),
		MessageIDs: []string{msgID.Hex()},
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for missing targets, got %v", err)
	}
}

func TestForwardChainMarksManyTimes(t *testing.T) {
	t.Parallel()
	if !forwardedManyTimes(5) || forwardedManyTimes(4) {
		t.Fatal("threshold should be 5")
	}
	src := model.Message{Forwarded: true, ForwardCount: 4, Content: "x", MessageType: model.MessageTypeText}
	count := 1
	if src.Forwarded || src.ForwardCount > 0 {
		count = src.ForwardCount
		if count < 1 {
			count = 1
		}
		count++
	}
	if count != 5 || !forwardedManyTimes(count) {
		t.Fatalf("expected count 5 many-times, got %d", count)
	}
}

type forwardMultiConvStore struct {
	forwardChatStore
	byID map[string]*model.Conversation
}

func (f *forwardMultiConvStore) FindConversationByID(ctx context.Context, id bson.ObjectID) (*model.Conversation, error) {
	if f.byID != nil {
		if conv, ok := f.byID[id.Hex()]; ok {
			cp := *conv
			return &cp, nil
		}
	}
	return f.forwardChatStore.FindConversationByID(ctx, id)
}
