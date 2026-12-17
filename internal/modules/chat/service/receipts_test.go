package service

import (
	"errors"
	"testing"

	"apis.iuqt/internal/modules/chat/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestMarkMessagesReadRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	svc := &Service{}
	_, err := svc.MarkMessagesRead(t.Context(), MarkReadInput{
		ReaderID:       bson.NewObjectID(),
		ConversationID: "bad",
		MessageIDs:     []string{bson.NewObjectID().Hex()},
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for conversation id, got %v", err)
	}

	_, err = svc.MarkMessagesRead(t.Context(), MarkReadInput{
		ReaderID:       bson.NewObjectID(),
		ConversationID: bson.NewObjectID().Hex(),
		MessageIDs:     nil,
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty message_ids, got %v", err)
	}

	_, err = svc.MarkMessagesRead(t.Context(), MarkReadInput{
		ReaderID:       bson.NewObjectID(),
		ConversationID: bson.NewObjectID().Hex(),
		MessageIDs:     []string{"not-an-id"},
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for bad message id, got %v", err)
	}
}

func TestMarkMessageDeliveredRejectsInvalidID(t *testing.T) {
	t.Parallel()

	svc := &Service{}
	_, err := svc.MarkMessageDelivered(t.Context(), "bad-id")
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestMarkMessagesDeliveredRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	svc := &Service{}
	_, err := svc.MarkMessagesDelivered(t.Context(), MarkDeliveredInput{
		RecipientID:    bson.NewObjectID(),
		ConversationID: "bad",
		MessageIDs:     []string{bson.NewObjectID().Hex()},
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for conversation id, got %v", err)
	}

	_, err = svc.MarkMessagesDelivered(t.Context(), MarkDeliveredInput{
		RecipientID:    bson.NewObjectID(),
		ConversationID: bson.NewObjectID().Hex(),
		MessageIDs:     nil,
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty message_ids, got %v", err)
	}
}

func TestLookupOutgoingReceiptStatusRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	svc := &Service{}
	_, err := svc.LookupOutgoingReceiptStatus(t.Context(), LookupReceiptStatusInput{
		SenderID:       bson.NewObjectID(),
		ConversationID: "bad",
		MessageIDs:     []string{bson.NewObjectID().Hex()},
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for conversation id, got %v", err)
	}

	_, err = svc.LookupOutgoingReceiptStatus(t.Context(), LookupReceiptStatusInput{
		SenderID:       bson.NewObjectID(),
		ConversationID: bson.NewObjectID().Hex(),
		MessageIDs:     nil,
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty message_ids, got %v", err)
	}
}

func TestAuthorizeConversationAccessForReceipts(t *testing.T) {
	t.Parallel()

	reader := bson.NewObjectID()
	if err := authorizeConversationAccess(nil, reader); !errors.Is(err, ErrConversationNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}

	conv := &model.Conversation{Participants: []bson.ObjectID{bson.NewObjectID(), bson.NewObjectID()}}
	if err := authorizeConversationAccess(conv, reader); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected forbidden for non-participant, got %v", err)
	}
}

func TestParseUniqueObjectIDs(t *testing.T) {
	t.Parallel()

	a := bson.NewObjectID()
	b := bson.NewObjectID()
	ids, err := parseUniqueObjectIDs([]string{a.Hex(), b.Hex(), a.Hex()}, "message_ids")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(ids) != 2 {
		t.Fatalf("expected duplicates collapsed, got %d", len(ids))
	}
}

func TestValidateMessagesForRead(t *testing.T) {
	t.Parallel()

	reader := bson.NewObjectID()
	sender := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	otherConversation := bson.NewObjectID()

	okMsgs := []model.Message{
		{ID: bson.NewObjectID(), ConversationID: conversationID, SenderID: sender, ReceiverID: reader, Status: model.MessageStatusSent},
		{ID: bson.NewObjectID(), ConversationID: conversationID, SenderID: sender, ReceiverID: reader, Status: model.MessageStatusDelivered},
	}
	gotSender, err := validateMessagesForRead(reader, conversationID, okMsgs)
	if err != nil || gotSender != sender {
		t.Fatalf("expected success, got sender=%v err=%v", gotSender, err)
	}

	// Already-read messages are still valid for the request; repo skips downgrade.
	okMsgs[0].Status = model.MessageStatusRead
	if _, err := validateMessagesForRead(reader, conversationID, okMsgs); err != nil {
		t.Fatalf("already-read messages should validate, got %v", err)
	}

	wrongConversation := []model.Message{
		{ID: bson.NewObjectID(), ConversationID: otherConversation, SenderID: sender, ReceiverID: reader},
	}
	if _, err := validateMessagesForRead(reader, conversationID, wrongConversation); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for wrong conversation, got %v", err)
	}

	ownSent := []model.Message{
		{ID: bson.NewObjectID(), ConversationID: conversationID, SenderID: reader, ReceiverID: sender},
	}
	if _, err := validateMessagesForRead(reader, conversationID, ownSent); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden when marking own sent message, got %v", err)
	}
}
