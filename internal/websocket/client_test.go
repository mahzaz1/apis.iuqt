package websocket

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"apis.iuqt/internal/modules/chat/service"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type stubChat struct {
	mu sync.Mutex

	sendCalls int
	lastSend  service.SendTextInput
	sendResp  *service.MessageResponse
	sendErr   error

	sendImageCalls int
	lastSendImage  service.SendImageInput
	sendImageResp  *service.MessageResponse
	sendImageErr   error

	sendVideoCalls int
	lastSendVideo  service.SendVideoInput
	sendVideoResp  *service.MessageResponse
	sendVideoErr   error

	sendAudioCalls int
	lastSendAudio  service.SendAudioInput
	sendAudioResp  *service.MessageResponse
	sendAudioErr   error

	deliverCalls int
	deliverID    string
	deliverResp  *service.DeliveredReceipt
	deliverErr   error

	readCalls int
	lastRead  service.MarkReadInput
	readResp  *service.ReadReceipt
	readErr   error

	newUnread       int64
	groupRecipients []bson.ObjectID
}

func (s *stubChat) SendTextMessage(ctx context.Context, in service.SendTextInput) (*service.MessageResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sendCalls++
	s.lastSend = in
	if s.sendErr != nil {
		return nil, s.sendErr
	}
	return s.sendResp, nil
}

func (s *stubChat) SendImageMessage(ctx context.Context, in service.SendImageInput) (*service.MessageResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sendImageCalls++
	s.lastSendImage = in
	if s.sendImageErr != nil {
		return nil, s.sendImageErr
	}
	return s.sendImageResp, nil
}

func (s *stubChat) SendVideoMessage(ctx context.Context, in service.SendVideoInput) (*service.MessageResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sendVideoCalls++
	s.lastSendVideo = in
	if s.sendVideoErr != nil {
		return nil, s.sendVideoErr
	}
	return s.sendVideoResp, nil
}

func (s *stubChat) SendAudioMessage(ctx context.Context, in service.SendAudioInput) (*service.MessageResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sendAudioCalls++
	s.lastSendAudio = in
	if s.sendAudioErr != nil {
		return nil, s.sendAudioErr
	}
	return s.sendAudioResp, nil
}

func (s *stubChat) SendDocumentMessage(ctx context.Context, in service.SendDocumentInput) (*service.MessageResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sendAudioErr != nil {
		return nil, s.sendAudioErr
	}
	return s.sendAudioResp, nil
}

func (s *stubChat) MarkMessageDelivered(ctx context.Context, messageID string) (*service.DeliveredReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deliverCalls++
	s.deliverID = messageID
	if s.deliverErr != nil {
		return nil, s.deliverErr
	}
	return s.deliverResp, nil
}

func (s *stubChat) MarkGroupMessageDelivered(ctx context.Context, messageID string, userID bson.ObjectID) (*service.DeliveredReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deliverCalls++
	s.deliverID = messageID
	if s.deliverErr != nil {
		return nil, s.deliverErr
	}
	if s.deliverResp != nil {
		cp := *s.deliverResp
		cp.UserID = userID.Hex()
		return &cp, nil
	}
	return &service.DeliveredReceipt{Changed: false}, nil
}

func (s *stubChat) MarkMessagesDelivered(ctx context.Context, in service.MarkDeliveredInput) (*service.DeliveredBatchReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deliverCalls += len(in.MessageIDs)
	if len(in.MessageIDs) > 0 {
		s.deliverID = in.MessageIDs[0]
	}
	if s.deliverErr != nil {
		return nil, s.deliverErr
	}
	if s.deliverResp != nil && s.deliverResp.Changed {
		cp := *s.deliverResp
		cp.UserID = in.RecipientID.Hex()
		return &service.DeliveredBatchReceipt{
			ConversationID: in.ConversationID,
			MessageIDs:     []string{cp.MessageID},
			DeliveredAt:    cp.DeliveredAt,
			UserID:         in.RecipientID.Hex(),
			Items:          []service.DeliveredReceipt{cp},
		}, nil
	}
	return &service.DeliveredBatchReceipt{
		ConversationID: in.ConversationID,
		UserID:         in.RecipientID.Hex(),
	}, nil
}

func (s *stubChat) MarkMessagesRead(ctx context.Context, in service.MarkReadInput) (*service.ReadReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readCalls++
	s.lastRead = in
	if s.readErr != nil {
		return nil, s.readErr
	}
	return s.readResp, nil
}

func (s *stubChat) BuildMessageNewPayload(ctx context.Context, msg *service.MessageResponse, recipientID ...bson.ObjectID) (*service.MessageNewPayload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &service.MessageNewPayload{
		ID:              msg.ID,
		ConversationID:  msg.ConversationID,
		SenderID:        msg.SenderID,
		ReceiverID:      msg.ReceiverID,
		MessageType:     msg.MessageType,
		Content:         msg.Content,
		MediaID:         msg.MediaID,
		URL:             msg.URL,
		DurationSeconds: msg.DurationSeconds,
		Status:          msg.Status,
		CreatedAt:       msg.CreatedAt,
		UpdatedAt:       msg.UpdatedAt,
		UnreadCount:     s.newUnread,
		Cursor:          "cursor-" + msg.ID,
	}, nil
}

func (s *stubChat) ListGroupRecipientIDs(ctx context.Context, conversationID string, excludeSender bson.ObjectID) ([]bson.ObjectID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]bson.ObjectID, 0, len(s.groupRecipients))
	for _, id := range s.groupRecipients {
		if id != excludeSender {
			out = append(out, id)
		}
	}
	return out, nil
}

func TestHandleGroupMessageFanout(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	senderID := bson.NewObjectID()
	memberA := bson.NewObjectID()
	memberB := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	messageID := bson.NewObjectID()

	sender := &Client{ID: "sender", UserID: senderID, hub: hub, send: make(chan []byte, 8), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	clientA := &Client{ID: "a", UserID: memberA, hub: hub, send: make(chan []byte, 8), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	clientB := &Client{ID: "b", UserID: memberB, hub: hub, send: make(chan []byte, 8), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	hub.Register(sender)
	hub.Register(clientA)
	hub.Register(clientB)

	now := time.Now().UTC()
	stub := &stubChat{
		sendResp: &service.MessageResponse{
			ID: messageID.Hex(), ConversationID: conversationID.Hex(),
			SenderID: senderID.Hex(), MessageType: "text", Content: "hi all",
			Status: "sent", CreatedAt: now, UpdatedAt: now,
		},
		deliverResp: &service.DeliveredReceipt{
			ConversationID: conversationID.Hex(),
			MessageID:      messageID.Hex(),
			DeliveredAt:    now,
			SenderID:       senderID.Hex(),
			Changed:        true,
		},
		newUnread:       1,
		groupRecipients: []bson.ObjectID{memberA, memberB},
	}
	sender.chat = stub

	raw := []byte(`{"type":"message.send","data":{"conversation_id":"` + conversationID.Hex() + `","content":"hi all"}}`)
	sender.handleIncoming(raw)

	assertEnvelopeType(t, readPayload(t, sender.send), EventMessageSent)
	assertEnvelopeType(t, readPayload(t, clientA.send), EventMessageNew)
	assertEnvelopeType(t, readPayload(t, clientB.send), EventMessageNew)
	// WhatsApp-like: WS fan-out alone must not mark delivered (needs client ACK).
	if stub.deliverCalls != 0 {
		t.Fatalf("online group fan-out must not auto-deliver, deliverCalls=%d", stub.deliverCalls)
	}
}

func TestHandleMessageSendIncludesUnreadCount(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	senderID := bson.NewObjectID()
	receiverID := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	messageID := bson.NewObjectID()

	sender := &Client{ID: "sender", UserID: senderID, hub: hub, send: make(chan []byte, 8), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	receiver := &Client{ID: "receiver", UserID: receiverID, hub: hub, send: make(chan []byte, 8), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	hub.Register(sender)
	hub.Register(receiver)

	now := time.Now().UTC()
	stub := &stubChat{
		sendResp: &service.MessageResponse{
			ID: messageID.Hex(), ConversationID: conversationID.Hex(),
			SenderID: senderID.Hex(), ReceiverID: receiverID.Hex(),
			MessageType: "text", Content: "Hello", Status: "sent",
			CreatedAt: now, UpdatedAt: now,
		},
		deliverResp: &service.DeliveredReceipt{
			ConversationID: conversationID.Hex(),
			MessageID:      messageID.Hex(),
			DeliveredAt:    now,
			SenderID:       senderID.Hex(),
			Changed:        true,
		},
		newUnread: 3,
	}
	sender.chat = stub

	raw := []byte(`{"type":"message.send","data":{"conversation_id":"` + conversationID.Hex() + `","content":"Hello"}}`)
	sender.handleIncoming(raw)

	assertEnvelopeType(t, readPayload(t, sender.send), EventMessageSent)
	newPayload := readPayload(t, receiver.send)
	assertEnvelopeType(t, newPayload, EventMessageNew)
	assertUnreadCount(t, newPayload, 3)
	if stub.deliverCalls != 0 {
		t.Fatalf("online private fan-out must not auto-deliver, deliverCalls=%d", stub.deliverCalls)
	}
}

func TestHandleMessageSendOfflineReceiverStaysSent(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	senderID := bson.NewObjectID()
	receiverID := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	messageID := bson.NewObjectID()

	sender := &Client{ID: "sender", UserID: senderID, hub: hub, send: make(chan []byte, 4), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	hub.Register(sender)

	stub := &stubChat{
		sendResp: &service.MessageResponse{
			ID: messageID.Hex(), ConversationID: conversationID.Hex(),
			SenderID: senderID.Hex(), ReceiverID: receiverID.Hex(),
			MessageType: "text", Content: "Hello", Status: "sent",
			CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		},
		newUnread: 1,
	}
	sender.chat = stub

	raw := []byte(`{"type":"message.send","data":{"conversation_id":"` + conversationID.Hex() + `","content":"Hello"}}`)
	sender.handleIncoming(raw)

	if stub.sendCalls != 1 {
		t.Fatalf("message must still be saved, sendCalls=%d", stub.sendCalls)
	}
	if stub.deliverCalls != 0 {
		t.Fatalf("offline receiver must not mark delivered, deliverCalls=%d", stub.deliverCalls)
	}
	assertEnvelopeType(t, readPayload(t, sender.send), EventMessageSent)
}

func TestHandleMessageReadNotifiesSenderAndReader(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	readerID := bson.NewObjectID()
	senderID := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	msg1 := bson.NewObjectID()
	msg2 := bson.NewObjectID()

	reader := &Client{ID: "reader", UserID: readerID, hub: hub, send: make(chan []byte, 4), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	sender := &Client{ID: "sender", UserID: senderID, hub: hub, send: make(chan []byte, 4), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	hub.Register(reader)
	hub.Register(sender)

	now := time.Now().UTC()
	stub := &stubChat{
		readResp: &service.ReadReceipt{
			ConversationID: conversationID.Hex(),
			MessageIDs:     []string{msg1.Hex(), msg2.Hex()},
			ReadAt:         now,
			UnreadCount:    1,
			SenderID:       senderID.Hex(),
			ReaderID:       readerID.Hex(),
		},
	}
	reader.chat = stub

	raw := []byte(`{"type":"message.read","data":{"conversation_id":"` + conversationID.Hex() + `","message_ids":["` + msg1.Hex() + `","` + msg2.Hex() + `"]}}`)
	reader.handleIncoming(raw)

	senderPayload := readPayload(t, sender.send)
	assertEnvelopeType(t, senderPayload, EventMessageRead)

	// Reader first receives notification.clear (multi-device tray sync), then message.read.
	readerFirst := readPayload(t, reader.send)
	assertEnvelopeType(t, readerFirst, EventNotificationClear)
	readerPayload := readPayload(t, reader.send)
	assertEnvelopeType(t, readerPayload, EventMessageRead)
	assertUnreadCount(t, readerPayload, 1)
}

func TestHandleMessageReadDuplicateIsNoop(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	readerID := bson.NewObjectID()
	senderID := bson.NewObjectID()
	reader := &Client{ID: "reader", UserID: readerID, hub: hub, send: make(chan []byte, 2), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	sender := &Client{ID: "sender", UserID: senderID, hub: hub, send: make(chan []byte, 2), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	hub.Register(reader)
	hub.Register(sender)

	stub := &stubChat{
		readResp: &service.ReadReceipt{
			ConversationID: bson.NewObjectID().Hex(),
			MessageIDs:     nil,
			ReadAt:         time.Now().UTC(),
			SenderID:       senderID.Hex(),
			ReaderID:       readerID.Hex(),
		},
	}
	reader.chat = stub

	raw := []byte(`{"type":"message.read","data":{"conversation_id":"` + bson.NewObjectID().Hex() + `","message_ids":["` + bson.NewObjectID().Hex() + `"]}}`)
	reader.handleIncoming(raw)

	select {
	case payload := <-sender.send:
		t.Fatalf("duplicate read should not notify sender, got %s", payload)
	case <-time.After(50 * time.Millisecond):
	}
	// notification.clear may still go to the reader; that is intentional and not a tick event.
	drainNonBlocking(reader.send)
}

func drainNonBlocking(ch <-chan []byte) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

func TestHandleMessageSendImageNotifiesReceiver(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	senderID := bson.NewObjectID()
	receiverID := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	messageID := bson.NewObjectID()
	mediaID := bson.NewObjectID()
	mediaURL := "/api/v1/media/" + mediaID.Hex()

	sender := &Client{ID: "sender", UserID: senderID, hub: hub, send: make(chan []byte, 8), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	receiver := &Client{ID: "receiver", UserID: receiverID, hub: hub, send: make(chan []byte, 8), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	hub.Register(sender)
	hub.Register(receiver)

	now := time.Now().UTC()
	mediaIDStr := mediaID.Hex()
	stub := &stubChat{
		sendImageResp: &service.MessageResponse{
			ID: messageID.Hex(), ConversationID: conversationID.Hex(),
			SenderID: senderID.Hex(), ReceiverID: receiverID.Hex(),
			MessageType: "image", MediaID: &mediaIDStr, URL: &mediaURL,
			Status: "sent", CreatedAt: now, UpdatedAt: now,
		},
		deliverResp: &service.DeliveredReceipt{
			ConversationID: conversationID.Hex(),
			MessageID:      messageID.Hex(),
			DeliveredAt:    now,
			SenderID:       senderID.Hex(),
			Changed:        true,
		},
		newUnread: 2,
	}
	sender.chat = stub

	raw := []byte(`{"type":"message.send_image","data":{"conversation_id":"` + conversationID.Hex() + `","media_id":"` + mediaID.Hex() + `"}}`)
	sender.handleIncoming(raw)

	if stub.sendImageCalls != 1 {
		t.Fatalf("sendImageCalls=%d", stub.sendImageCalls)
	}
	assertEnvelopeType(t, readPayload(t, sender.send), EventMessageSent)
	newPayload := readPayload(t, receiver.send)
	assertEnvelopeType(t, newPayload, EventMessageNew)

	var env Envelope
	if err := json.Unmarshal(newPayload, &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var data map[string]any
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("data: %v", err)
	}
	if data["message_type"] != "image" || data["media_id"] != mediaID.Hex() {
		t.Fatalf("unexpected message.new data: %+v", data)
	}
	if data["url"] != mediaURL {
		t.Fatalf("expected retrieval url, got %+v", data["url"])
	}
	if stub.deliverCalls != 0 {
		t.Fatalf("image fan-out must not auto-deliver, deliverCalls=%d", stub.deliverCalls)
	}
}

func TestHandleMessageSendVideoNotifiesReceiver(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	senderID := bson.NewObjectID()
	receiverID := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	messageID := bson.NewObjectID()
	mediaID := bson.NewObjectID()
	mediaURL := "/api/v1/media/" + mediaID.Hex()

	sender := &Client{ID: "sender", UserID: senderID, hub: hub, send: make(chan []byte, 8), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	receiver := &Client{ID: "receiver", UserID: receiverID, hub: hub, send: make(chan []byte, 8), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	hub.Register(sender)
	hub.Register(receiver)

	now := time.Now().UTC()
	mediaIDStr := mediaID.Hex()
	stub := &stubChat{
		sendVideoResp: &service.MessageResponse{
			ID: messageID.Hex(), ConversationID: conversationID.Hex(),
			SenderID: senderID.Hex(), ReceiverID: receiverID.Hex(),
			MessageType: "video", MediaID: &mediaIDStr, URL: &mediaURL,
			Status: "sent", CreatedAt: now, UpdatedAt: now,
		},
		deliverResp: &service.DeliveredReceipt{
			ConversationID: conversationID.Hex(),
			MessageID:      messageID.Hex(),
			DeliveredAt:    now,
			SenderID:       senderID.Hex(),
			Changed:        true,
		},
		newUnread: 1,
	}
	sender.chat = stub

	raw := []byte(`{"type":"message.send_video","data":{"conversation_id":"` + conversationID.Hex() + `","media_id":"` + mediaID.Hex() + `"}}`)
	sender.handleIncoming(raw)

	if stub.sendVideoCalls != 1 {
		t.Fatalf("sendVideoCalls=%d", stub.sendVideoCalls)
	}
	assertEnvelopeType(t, readPayload(t, sender.send), EventMessageSent)
	newPayload := readPayload(t, receiver.send)
	assertEnvelopeType(t, newPayload, EventMessageNew)

	var env Envelope
	if err := json.Unmarshal(newPayload, &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var data map[string]any
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("data: %v", err)
	}
	if data["message_type"] != "video" || data["media_id"] != mediaID.Hex() || data["url"] != mediaURL {
		t.Fatalf("unexpected message.new data: %+v", data)
	}
	if stub.deliverCalls != 0 {
		t.Fatalf("video fan-out must not auto-deliver, deliverCalls=%d", stub.deliverCalls)
	}
}

func TestHandleMessageSendAudioNotifiesReceiver(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	senderID := bson.NewObjectID()
	receiverID := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	messageID := bson.NewObjectID()
	mediaID := bson.NewObjectID()
	mediaURL := "/api/v1/media/" + mediaID.Hex()
	duration := 18

	sender := &Client{ID: "sender", UserID: senderID, hub: hub, send: make(chan []byte, 8), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	receiver := &Client{ID: "receiver", UserID: receiverID, hub: hub, send: make(chan []byte, 8), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	hub.Register(sender)
	hub.Register(receiver)

	now := time.Now().UTC()
	mediaIDStr := mediaID.Hex()
	stub := &stubChat{
		sendAudioResp: &service.MessageResponse{
			ID: messageID.Hex(), ConversationID: conversationID.Hex(),
			SenderID: senderID.Hex(), ReceiverID: receiverID.Hex(),
			MessageType: "audio", MediaID: &mediaIDStr, URL: &mediaURL,
			DurationSeconds: &duration, Status: "sent", CreatedAt: now, UpdatedAt: now,
		},
		deliverResp: &service.DeliveredReceipt{
			ConversationID: conversationID.Hex(),
			MessageID:      messageID.Hex(),
			DeliveredAt:    now,
			SenderID:       senderID.Hex(),
			Changed:        true,
		},
		newUnread: 4,
	}
	sender.chat = stub

	raw := []byte(`{"type":"message.send_audio","data":{"conversation_id":"` + conversationID.Hex() + `","media_id":"` + mediaID.Hex() + `","duration_seconds":18}}`)
	sender.handleIncoming(raw)

	if stub.sendAudioCalls != 1 {
		t.Fatalf("sendAudioCalls=%d", stub.sendAudioCalls)
	}
	if stub.lastSendAudio.DurationSeconds == nil || *stub.lastSendAudio.DurationSeconds != 18 {
		t.Fatalf("duration not passed: %+v", stub.lastSendAudio.DurationSeconds)
	}
	assertEnvelopeType(t, readPayload(t, sender.send), EventMessageSent)
	newPayload := readPayload(t, receiver.send)
	assertEnvelopeType(t, newPayload, EventMessageNew)

	var env Envelope
	if err := json.Unmarshal(newPayload, &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var data map[string]any
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("data: %v", err)
	}
	if data["message_type"] != "audio" || data["media_id"] != mediaID.Hex() {
		t.Fatalf("unexpected message.new: %+v", data)
	}
	if data["url"] != mediaURL {
		t.Fatalf("url=%v", data["url"])
	}
	if int(data["duration_seconds"].(float64)) != 18 {
		t.Fatalf("duration=%v", data["duration_seconds"])
	}
	if stub.deliverCalls != 0 {
		t.Fatalf("audio fan-out must not auto-deliver, deliverCalls=%d", stub.deliverCalls)
	}
}

func TestHandleMessageSendValidationError(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	sender := &Client{
		ID: "sender", UserID: bson.NewObjectID(), hub: hub,
		chat: &stubChat{sendErr: service.ErrInvalidInput},
		send: make(chan []byte, 2), done: make(chan struct{}), recentNew: map[string]struct{}{},
	}
	hub.Register(sender)

	sender.handleIncoming([]byte(`{"type":"message.send","data":{"conversation_id":"bad","content":""}}`))
	payload := readPayload(t, sender.send)
	env, err := DecodeEnvelope(payload)
	if err != nil || env.Type != EventError || env.Error == nil {
		t.Fatalf("expected error envelope, got %+v err=%v", env, err)
	}
}

func TestHandleMessageAckDeliveredNotifiesSender(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	senderID := bson.NewObjectID()
	recipientID := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	messageID := bson.NewObjectID()

	sender := &Client{
		ID: "sender", UserID: senderID, hub: hub,
		send: make(chan []byte, 2), done: make(chan struct{}), recentNew: map[string]struct{}{},
	}
	recipient := &Client{
		ID: "recipient", UserID: recipientID, hub: hub,
		send: make(chan []byte, 2), done: make(chan struct{}), recentNew: map[string]struct{}{},
		chat: &stubChat{
			deliverResp: &service.DeliveredReceipt{
				ConversationID: conversationID.Hex(),
				MessageID:      messageID.Hex(),
				DeliveredAt:    time.Now().UTC(),
				SenderID:       senderID.Hex(),
				Changed:        true,
			},
		},
	}
	hub.Register(sender)
	hub.Register(recipient)

	raw := []byte(`{"type":"message.ack_delivered","data":{"conversation_id":"` + conversationID.Hex() + `","message_ids":["` + messageID.Hex() + `"]}}`)
	recipient.handleIncoming(raw)

	assertEnvelopeType(t, readPayload(t, sender.send), EventMessageDelivered)
}

func readPayload(t *testing.T, ch <-chan []byte) []byte {
	t.Helper()
	select {
	case payload := <-ch:
		return payload
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for websocket payload")
		return nil
	}
}

func assertEnvelopeType(t *testing.T, payload []byte, want string) {
	t.Helper()
	var env Envelope
	if err := json.Unmarshal(payload, &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if env.Type != want {
		t.Fatalf("expected type %s, got %s", want, env.Type)
	}
}

func assertUnreadCount(t *testing.T, payload []byte, want int64) {
	t.Helper()
	var env Envelope
	if err := json.Unmarshal(payload, &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var data struct {
		UnreadCount int64 `json:"unread_count"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("unmarshal data: %v", err)
	}
	if data.UnreadCount != want {
		t.Fatalf("expected unread_count=%d, got %d", want, data.UnreadCount)
	}
}
