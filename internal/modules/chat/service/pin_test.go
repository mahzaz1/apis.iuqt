package service

import (
	"errors"
	"testing"
	"time"

	"apis.iuqt/internal/modules/chat/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestParsePinDuration(t *testing.T) {
	t.Parallel()

	at, err := parsePinDuration("24h")
	if err != nil || at.Before(time.Now().UTC().Add(23*time.Hour)) {
		t.Fatalf("24h: %v %v", at, err)
	}
	at, err = parsePinDuration("7d")
	if err != nil || at.Before(time.Now().UTC().Add(6*24*time.Hour)) {
		t.Fatalf("7d: %v %v", at, err)
	}
	at, err = parsePinDuration("30d")
	if err != nil || at.Before(time.Now().UTC().Add(29*24*time.Hour)) {
		t.Fatalf("30d: %v %v", at, err)
	}
	if _, err := parsePinDuration(""); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty: %v", err)
	}
	if _, err := parsePinDuration("1h"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bad: %v", err)
	}
}

func TestPinMessageSharedAndAnyoneUnpins(t *testing.T) {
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
			SenderID:       userA,
			ReceiverID:     userB,
			MessageType:    model.MessageTypeText,
			Content:        "pin me",
			Status:         model.MessageStatusSent,
			CreatedAt:      now,
			UpdatedAt:      now,
		}},
	}
	svc := newServiceWithDeps(store, nil)

	pinned, err := svc.PinMessage(t.Context(), PinMessageInput{
		UserID:         userA,
		ConversationID: conversationID.Hex(),
		MessageID:      msgID.Hex(),
		Duration:       "24h",
	})
	if err != nil {
		t.Fatalf("PinMessage: %v", err)
	}
	if pinned.Pinned == nil || pinned.Pinned.MessageID != msgID.Hex() {
		t.Fatalf("unexpected pin: %+v", pinned)
	}
	if len(store.conv.PinnedMessages) != 1 {
		t.Fatalf("expected 1 pin stored, got %d", len(store.conv.PinnedMessages))
	}

	// Peer can unpin.
	unpinned, err := svc.UnpinMessage(t.Context(), UnpinMessageInput{
		UserID:         userB,
		ConversationID: conversationID.Hex(),
		MessageID:      msgID.Hex(),
	})
	if err != nil {
		t.Fatalf("UnpinMessage: %v", err)
	}
	if !unpinned.Unpinned || len(store.conv.PinnedMessages) != 0 {
		t.Fatalf("expected empty pins after unpin: %+v store=%+v", unpinned, store.conv.PinnedMessages)
	}
}

func TestPinMessageRejectsMaxAndDeleted(t *testing.T) {
	t.Parallel()

	userA := bson.NewObjectID()
	userB := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	now := time.Now().UTC()

	msgs := make([]model.Message, 0, 4)
	ids := make([]bson.ObjectID, 0, 4)
	for i := 0; i < 4; i++ {
		id := bson.NewObjectID()
		ids = append(ids, id)
		msgs = append(msgs, model.Message{
			ID:             id,
			ConversationID: conversationID,
			SenderID:       userA,
			ReceiverID:     userB,
			MessageType:    model.MessageTypeText,
			Content:        "m",
			Status:         model.MessageStatusSent,
			CreatedAt:      now,
			UpdatedAt:      now,
		})
	}
	deletedAt := now
	msgs[3].DeletedForEveryoneAt = &deletedAt
	msgs[3].Content = ""

	store := &deleteChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID:           conversationID,
				Type:         model.ConversationTypePrivate,
				Participants: []bson.ObjectID{userA, userB},
			},
			friends: true,
		},
		messages: msgs,
	}
	svc := newServiceWithDeps(store, nil)

	for i := 0; i < 3; i++ {
		if _, err := svc.PinMessage(t.Context(), PinMessageInput{
			UserID: userA, ConversationID: conversationID.Hex(),
			MessageID: ids[i].Hex(), Duration: "7d",
		}); err != nil {
			t.Fatalf("pin %d: %v", i, err)
		}
	}
	_, err := svc.PinMessage(t.Context(), PinMessageInput{
		UserID: userA, ConversationID: conversationID.Hex(),
		MessageID: ids[3].Hex(), Duration: "7d",
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for deleted/4th, got %v", err)
	}

	// Fresh 4th non-deleted should hit max pins.
	fourth := bson.NewObjectID()
	store.messages = append(store.messages, model.Message{
		ID: fourth, ConversationID: conversationID, SenderID: userA, ReceiverID: userB,
		MessageType: model.MessageTypeText, Content: "extra", Status: model.MessageStatusSent,
		CreatedAt: now, UpdatedAt: now,
	})
	_, err = svc.PinMessage(t.Context(), PinMessageInput{
		UserID: userA, ConversationID: conversationID.Hex(),
		MessageID: fourth.Hex(), Duration: "24h",
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected max pins ErrInvalidInput, got %v", err)
	}
}

func TestDropPinsOnDeleteForEveryone(t *testing.T) {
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
				PinnedMessages: []model.PinnedMessage{{
					MessageID: msgID,
					PinnedBy:  userA,
					PinnedAt:  now,
					ExpiresAt: now.Add(time.Hour),
				}},
			},
			friends: true,
		},
		messages: []model.Message{{
			ID: msgID, ConversationID: conversationID, SenderID: userA, ReceiverID: userB,
			MessageType: model.MessageTypeText, Content: "bye", Status: model.MessageStatusSent,
			CreatedAt: now, UpdatedAt: now,
		}},
	}
	svc := newServiceWithDeps(store, nil)

	result, err := svc.DeleteMessages(t.Context(), DeleteMessagesInput{
		UserID: userA, ConversationID: conversationID.Hex(),
		MessageIDs: []string{msgID.Hex()}, ForEveryone: true,
	})
	if err != nil {
		t.Fatalf("DeleteMessages: %v", err)
	}
	if result.PinDrop == nil || !result.PinDrop.Unpinned {
		t.Fatalf("expected pin drop on delete for everyone: %+v", result.PinDrop)
	}
	if len(store.conv.PinnedMessages) != 0 {
		t.Fatalf("pins should be cleared, got %+v", store.conv.PinnedMessages)
	}
}
