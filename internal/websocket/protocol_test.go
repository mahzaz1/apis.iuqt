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

func TestDecodeMessageSendImageData(t *testing.T) {
	t.Parallel()

	raw := []byte(`{"type":"message.send_image","data":{"conversation_id":"674b00000000000000000010","media_id":"674d00000000000000000001"}}`)
	env, err := DecodeEnvelope(raw)
	if err != nil {
		t.Fatalf("DecodeEnvelope: %v", err)
	}
	if env.Type != EventMessageSendImage {
		t.Fatalf("type=%q", env.Type)
	}
	data, err := DecodeMessageSendImageData(env.Data)
	if err != nil {
		t.Fatalf("DecodeMessageSendImageData: %v", err)
	}
	if data.ConversationID != "674b00000000000000000010" || data.MediaID != "674d00000000000000000001" {
		t.Fatalf("unexpected data: %+v", data)
	}
	if _, err := DecodeMessageSendImageData(json.RawMessage(`{"conversation_id":"x"}`)); err == nil {
		t.Fatal("expected error for missing media_id")
	}
}

func TestDecodeMessageSendVideoData(t *testing.T) {
	t.Parallel()

	raw := []byte(`{"type":"message.send_video","data":{"conversation_id":"674b00000000000000000010","media_id":"674d00000000000000000002"}}`)
	env, err := DecodeEnvelope(raw)
	if err != nil {
		t.Fatalf("DecodeEnvelope: %v", err)
	}
	if env.Type != EventMessageSendVideo {
		t.Fatalf("type=%q", env.Type)
	}
	data, err := DecodeMessageSendVideoData(env.Data)
	if err != nil {
		t.Fatalf("DecodeMessageSendVideoData: %v", err)
	}
	if data.ConversationID != "674b00000000000000000010" || data.MediaID != "674d00000000000000000002" {
		t.Fatalf("unexpected data: %+v", data)
	}
}

func TestDecodeMessageSendAudioData(t *testing.T) {
	t.Parallel()

	raw := []byte(`{"type":"message.send_audio","data":{"conversation_id":"674b00000000000000000010","media_id":"674d00000000000000000003","duration_seconds":18}}`)
	env, err := DecodeEnvelope(raw)
	if err != nil {
		t.Fatalf("DecodeEnvelope: %v", err)
	}
	if env.Type != EventMessageSendAudio {
		t.Fatalf("type=%q", env.Type)
	}
	data, err := DecodeMessageSendAudioData(env.Data)
	if err != nil {
		t.Fatalf("DecodeMessageSendAudioData: %v", err)
	}
	if data.ConversationID != "674b00000000000000000010" || data.MediaID != "674d00000000000000000003" {
		t.Fatalf("unexpected data: %+v", data)
	}
	if data.DurationSeconds == nil || *data.DurationSeconds != 18 {
		t.Fatalf("duration: %+v", data.DurationSeconds)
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
