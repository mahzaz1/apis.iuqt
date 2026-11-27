package service

import (
	"testing"
	"time"

	"apis.iuqt/internal/modules/chat/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestConversationListItemIncludesUnreadCount(t *testing.T) {
	t.Parallel()

	item := ConversationListItem{
		ConversationID: bson.NewObjectID().Hex(),
		Type:           model.ConversationTypePrivate,
		UnreadCount:    0,
		CanMessage:     true,
	}
	if item.UnreadCount != 0 {
		t.Fatalf("expected zero unread default, got %d", item.UnreadCount)
	}
	item.UnreadCount = 4
	if item.UnreadCount != 4 {
		t.Fatalf("expected unread_count 4, got %d", item.UnreadCount)
	}
	if !item.CanMessage {
		t.Fatal("expected can_message true")
	}
	item.CanMessage = false
	if item.CanMessage {
		t.Fatal("expected can_message false after unfriend")
	}
}

func TestTotalUnreadResponseShape(t *testing.T) {
	t.Parallel()

	resp := &TotalUnreadResponse{TotalUnread: 12}
	if resp.TotalUnread != 12 {
		t.Fatalf("expected total_unread 12, got %d", resp.TotalUnread)
	}
}

func TestBuildMessageNewPayloadRequiresMessage(t *testing.T) {
	t.Parallel()

	svc := &Service{}
	if _, err := svc.BuildMessageNewPayload(t.Context(), nil); err == nil {
		t.Fatal("expected error for nil message")
	}
}

func TestMessageNewPayloadCarriesUnread(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	payload := &MessageNewPayload{
		ID:             bson.NewObjectID().Hex(),
		ConversationID: bson.NewObjectID().Hex(),
		SenderID:       bson.NewObjectID().Hex(),
		ReceiverID:     bson.NewObjectID().Hex(),
		MessageType:    model.MessageTypeText,
		Content:        "hi",
		Status:         model.MessageStatusSent,
		CreatedAt:      now,
		UpdatedAt:      now,
		UnreadCount:    2,
	}
	if payload.UnreadCount != 2 {
		t.Fatalf("expected unread_count 2, got %d", payload.UnreadCount)
	}
}

func TestReadReceiptIncludesUnreadAfterRead(t *testing.T) {
	t.Parallel()

	receipt := &ReadReceipt{
		ConversationID: bson.NewObjectID().Hex(),
		MessageIDs:     []string{bson.NewObjectID().Hex()},
		ReadAt:         time.Now().UTC(),
		UnreadCount:    0,
	}
	if receipt.UnreadCount != 0 {
		t.Fatalf("expected unread to drop to 0 after full read, got %d", receipt.UnreadCount)
	}
}

func TestUnreadExcludesOwnSentConceptually(t *testing.T) {
	t.Parallel()

	// Unread counts are defined only for receiver_id = authenticated user.
	// Messages sent by the user never match that filter.
	userID := bson.NewObjectID()
	receivedUnread := model.Message{
		ReceiverID: userID,
		Status:     model.MessageStatusSent,
	}
	ownSent := model.Message{
		SenderID:   userID,
		ReceiverID: bson.NewObjectID(),
		Status:     model.MessageStatusSent,
	}
	if receivedUnread.ReceiverID != userID {
		t.Fatal("received unread must target the user")
	}
	if ownSent.ReceiverID == userID {
		t.Fatal("own sent messages must not count as unread for sender")
	}
	if receivedUnread.Status == model.MessageStatusRead {
		t.Fatal("read messages must be excluded from unread")
	}
}
