package websocket

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"apis.iuqt/internal/modules/chat/service"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestDecodeEnvelopeAndMessageSend(t *testing.T) {
	t.Parallel()

	raw := []byte(`{"type":"message.send","data":{"conversation_id":"674b00000000000000000010","content":"Hello"}}`)
	env, err := DecodeEnvelope(raw)
	if err != nil {
		t.Fatalf("DecodeEnvelope: %v", err)
	}
	if env.Type != EventMessageSend {
		t.Fatalf("unexpected type %q", env.Type)
	}

	data, err := DecodeMessageSendData(env.Data)
	if err != nil {
		t.Fatalf("DecodeMessageSendData: %v", err)
	}
	if data.ConversationID != "674b00000000000000000010" || data.Content != "Hello" {
		t.Fatalf("unexpected data: %+v", data)
	}
}

func TestDecodeEnvelopeRejectsMalformed(t *testing.T) {
	t.Parallel()

	if _, err := DecodeEnvelope([]byte(`{`)); err == nil {
		t.Fatal("expected error for malformed JSON")
	}
	if _, err := DecodeEnvelope([]byte(`{"data":{}}`)); err == nil {
		t.Fatal("expected error for missing type")
	}
	if _, err := DecodeMessageSendData(nil); err == nil {
		t.Fatal("expected error for empty data")
	}
	if _, err := DecodeMessageSendData(json.RawMessage(`{"content":"hi"}`)); err == nil {
		t.Fatal("expected error for missing conversation_id")
	}
}

func TestMessageSentAndNewEnvelopes(t *testing.T) {
	t.Parallel()

	msg := &service.MessageResponse{
		ID:             bson.NewObjectID().Hex(),
		ConversationID: bson.NewObjectID().Hex(),
		SenderID:       bson.NewObjectID().Hex(),
		ReceiverID:     bson.NewObjectID().Hex(),
		MessageType:    "text",
		Content:        "Hello",
		Status:         "sent",
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	}

	sent, err := NewDataEnvelope(EventMessageSent, msg)
	if err != nil {
		t.Fatalf("message.sent: %v", err)
	}
	newEnv, err := NewDataEnvelope(EventMessageNew, msg)
	if err != nil {
		t.Fatalf("message.new: %v", err)
	}
	if sent.Type != EventMessageSent || newEnv.Type != EventMessageNew {
		t.Fatalf("unexpected types: %s %s", sent.Type, newEnv.Type)
	}

	payload, err := EncodeEnvelope(sent)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	decoded, err := DecodeEnvelope(payload)
	if err != nil || decoded.Type != EventMessageSent {
		t.Fatalf("round-trip failed: %+v err=%v", decoded, err)
	}
}

func TestMapServiceErrorCode(t *testing.T) {
	t.Parallel()

	if got := mapServiceErrorCode(service.ErrInvalidInput); got != "invalid_input" {
		t.Fatalf("got %s", got)
	}
	if got := mapServiceErrorCode(service.ErrForbidden); got != "forbidden" {
		t.Fatalf("got %s", got)
	}
	if got := mapServiceErrorCode(service.ErrConversationNotFound); got != "not_found" {
		t.Fatalf("got %s", got)
	}
	if got := mapServiceErrorCode(errors.New("boom")); got != "internal_error" {
		t.Fatalf("got %s", got)
	}
}
