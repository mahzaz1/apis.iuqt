package websocket

import (
	"testing"
	"time"

	"apis.iuqt/internal/modules/chat/service"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestReconnectDoesNotRemoveOtherDevice(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	userID := bson.NewObjectID()

	deviceA := &Client{ID: "device-a", UserID: userID, send: make(chan []byte, 2), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	deviceB := &Client{ID: "device-b", UserID: userID, send: make(chan []byte, 2), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	hub.Register(deviceA)
	hub.Register(deviceB)

	// Abrupt disconnect of device A (reconnect will create a new Client instance).
	hub.Unregister(deviceA)
	deviceA.Close()

	if !hub.IsRegistered(deviceB) {
		t.Fatal("device B must remain registered after device A disconnects")
	}
	if hub.ConnectionCount(userID) != 1 {
		t.Fatalf("expected 1 remaining connection, got %d", hub.ConnectionCount(userID))
	}

	deviceA2 := &Client{ID: "device-a-reconnected", UserID: userID, send: make(chan []byte, 2), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	hub.Register(deviceA2)

	if hub.ConnectionCount(userID) != 2 {
		t.Fatalf("expected 2 connections after reconnect, got %d", hub.ConnectionCount(userID))
	}
	if hub.IsRegistered(deviceA) {
		t.Fatal("old disconnected instance must not stay registered")
	}
}

func TestAbruptUnregisterIsIdempotent(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	userID := bson.NewObjectID()
	client := &Client{ID: "1", UserID: userID, send: make(chan []byte, 1), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	hub.Register(client)

	hub.Unregister(client)
	hub.Unregister(client) // writePump + readPump may both unregister

	if hub.HasConnection(userID) {
		t.Fatal("expected no connections after abrupt cleanup")
	}
}

func TestOfflineDeliveryDoesNotMarkDelivered(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	senderID := bson.NewObjectID()
	receiverID := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	messageID := bson.NewObjectID()

	sender := &Client{
		ID: "sender", UserID: senderID, hub: hub,
		send: make(chan []byte, 4), done: make(chan struct{}),
		recentNew: map[string]struct{}{},
	}
	hub.Register(sender)

	stub := &stubChat{
		sendResp: &service.MessageResponse{
			ID: messageID.Hex(), ConversationID: conversationID.Hex(),
			SenderID: senderID.Hex(), ReceiverID: receiverID.Hex(),
			MessageType: "text", Content: "missed", Status: "sent",
			CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		},
		newUnread: 1,
	}
	sender.chat = stub

	raw := []byte(`{"type":"message.send","data":{"conversation_id":"` + conversationID.Hex() + `","content":"missed"}}`)
	sender.handleIncoming(raw)

	if stub.sendCalls != 1 {
		t.Fatalf("message must be saved while offline, sendCalls=%d", stub.sendCalls)
	}
	if stub.deliverCalls != 0 {
		t.Fatalf("reconnect/history path must not auto-deliver; deliverCalls=%d", stub.deliverCalls)
	}
	assertEnvelopeType(t, readPayload(t, sender.send), EventMessageSent)
}

func TestMessageNewDedupeOnSameConnection(t *testing.T) {
	t.Parallel()

	client := &Client{
		ID: "1", UserID: bson.NewObjectID(),
		send: make(chan []byte, 2), done: make(chan struct{}),
		recentNew: map[string]struct{}{},
	}
	payload := []byte(`{"type":"message.new"}`)
	if !client.TrySendMessageNew("msg-1", payload) {
		t.Fatal("first delivery should succeed")
	}
	if client.TrySendMessageNew("msg-1", payload) {
		t.Fatal("duplicate message.new on same connection should be skipped")
	}
	if !client.TrySendMessageNew("msg-2", payload) {
		t.Fatal("different message id should still deliver")
	}
}

func TestSendMessageNewToUserCountsUniqueConnections(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	userID := bson.NewObjectID()
	c1 := &Client{ID: "1", UserID: userID, send: make(chan []byte, 2), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	c2 := &Client{ID: "2", UserID: userID, send: make(chan []byte, 2), done: make(chan struct{}), recentNew: map[string]struct{}{}}
	hub.Register(c1)
	hub.Register(c2)

	payload := []byte(`{"type":"message.new"}`)
	if got := hub.SendMessageNewToUser(userID, "m1", payload); got != 2 {
		t.Fatalf("expected 2 deliveries, got %d", got)
	}
	if got := hub.SendMessageNewToUser(userID, "m1", payload); got != 0 {
		t.Fatalf("expected deduped second fanout, got %d", got)
	}
}

func TestConnectionReadyPayload(t *testing.T) {
	t.Parallel()

	data := ConnectionReadyData{
		ConnectionID: "abc",
		UserID:       bson.NewObjectID().Hex(),
		ServerTime:   time.Now().UTC().Format(time.RFC3339Nano),
		Sync: SyncHint{
			HistoryPath:       "/api/v1/chat/conversations/{conversation_id}/messages",
			ConversationsPath: "/api/v1/chat/conversations",
			UseCursor:         true,
			DedupeBy:          "message_id",
		},
	}
	env, err := NewDataEnvelope(EventConnectionReady, data)
	if err != nil {
		t.Fatalf("encode ready: %v", err)
	}
	if env.Type != EventConnectionReady {
		t.Fatalf("unexpected type %s", env.Type)
	}
}
