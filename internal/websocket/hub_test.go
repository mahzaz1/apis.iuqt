package websocket

import (
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestHubRegisterUnregisterMultipleConnections(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	userID := bson.NewObjectID()
	otherID := bson.NewObjectID()

	c1 := &Client{ID: "1", UserID: userID, send: make(chan []byte, 2), done: make(chan struct{})}
	c2 := &Client{ID: "2", UserID: userID, send: make(chan []byte, 2), done: make(chan struct{})}
	c3 := &Client{ID: "3", UserID: otherID, send: make(chan []byte, 2), done: make(chan struct{})}

	hub.Register(c1)
	hub.Register(c2)
	hub.Register(c3)

	if hub.ConnectionCount(userID) != 2 {
		t.Fatalf("expected 2 connections for user, got %d", hub.ConnectionCount(userID))
	}
	if hub.ConnectionCount(otherID) != 1 {
		t.Fatalf("expected 1 connection for other user, got %d", hub.ConnectionCount(otherID))
	}

	hub.Unregister(c1)
	if hub.ConnectionCount(userID) != 1 {
		t.Fatalf("expected 1 connection after unregister, got %d", hub.ConnectionCount(userID))
	}

	hub.Unregister(c2)
	if hub.HasConnection(userID) {
		t.Fatal("expected user to have no connections")
	}
	if hub.ConnectionCount(otherID) != 1 {
		t.Fatalf("other user should remain connected, got %d", hub.ConnectionCount(otherID))
	}
}

func TestHubSendToUserDeliversToAllConnections(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	userID := bson.NewObjectID()
	c1 := &Client{ID: "1", UserID: userID, send: make(chan []byte, 2), done: make(chan struct{})}
	c2 := &Client{ID: "2", UserID: userID, send: make(chan []byte, 2), done: make(chan struct{})}
	hub.Register(c1)
	hub.Register(c2)

	payload := []byte(`{"type":"message.new"}`)
	delivered := hub.SendToUser(userID, payload)
	if delivered != 2 {
		t.Fatalf("expected 2 deliveries, got %d", delivered)
	}

	select {
	case got := <-c1.send:
		if string(got) != string(payload) {
			t.Fatalf("unexpected payload on c1: %s", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for c1")
	}
	select {
	case got := <-c2.send:
		if string(got) != string(payload) {
			t.Fatalf("unexpected payload on c2: %s", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for c2")
	}
}

func TestHubSendToUserOfflineIsNoop(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	delivered := hub.SendToUser(bson.NewObjectID(), []byte(`{"type":"message.new"}`))
	if delivered != 0 {
		t.Fatalf("expected 0 deliveries for offline user, got %d", delivered)
	}
}

func TestHubReplaceUserSessionsNotifiesAndCloses(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	userID := bson.NewObjectID()
	c1 := &Client{ID: "1", UserID: userID, send: make(chan []byte, 2), done: make(chan struct{})}
	c2 := &Client{ID: "2", UserID: userID, send: make(chan []byte, 2), done: make(chan struct{})}
	hub.Register(c1)
	hub.Register(c2)

	payload := []byte(`{"type":"session.replaced"}`)
	notified := hub.ReplaceUserSessions(userID, payload)
	if notified != 2 {
		t.Fatalf("expected 2 notified, got %d", notified)
	}

	select {
	case got := <-c1.send:
		if string(got) != string(payload) {
			t.Fatalf("unexpected payload: %s", got)
		}
	default:
		t.Fatal("expected payload on c1 before close")
	}
	select {
	case <-c1.done:
	case <-time.After(time.Second):
		t.Fatal("expected c1 closed")
	}
	select {
	case <-c2.done:
	case <-time.After(time.Second):
		t.Fatal("expected c2 closed")
	}
}

func TestClientTrySendAfterClose(t *testing.T) {
	t.Parallel()

	client := &Client{
		ID:     "1",
		UserID: bson.NewObjectID(),
		send:   make(chan []byte, 1),
		done:   make(chan struct{}),
	}
	client.Close()
	if client.TrySend([]byte("x")) {
		t.Fatal("expected TrySend to fail after close")
	}
}
