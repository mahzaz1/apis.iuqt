package websocket

import (
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestShouldPushMessageVisibility(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	userID := bson.NewObjectID()
	convA := bson.NewObjectID().Hex()
	convB := bson.NewObjectID().Hex()

	if !hub.ShouldPushMessage(userID, convA) {
		t.Fatal("no connections → should push")
	}

	client := &Client{
		ID: "c1", UserID: userID, hub: hub,
		send: make(chan []byte, 2), done: make(chan struct{}),
		recentNew: map[string]struct{}{},
		appState:  appStateForeground,
	}
	hub.Register(client)

	// Open app, no chat reported → WS already delivered; do not also tray-push.
	if hub.ShouldPushMessage(userID, convA) {
		t.Fatal("foreground without active chat → should NOT push (avoid duplicates)")
	}

	client.SetVisibility(appStateForeground, convA, false)
	if hub.ShouldPushMessage(userID, convA) {
		t.Fatal("viewing convA → should not push")
	}
	if !hub.ShouldPushMessage(userID, convB) {
		t.Fatal("viewing convA, message for convB → should push")
	}

	client.SetVisibility(appStateBackground, "", false)
	if !hub.ShouldPushMessage(userID, convA) {
		t.Fatal("background → should push")
	}
}

func TestClientVisibilityClear(t *testing.T) {
	t.Parallel()

	c := &Client{appState: appStateForeground}
	c.SetVisibility(appStateForeground, "abc", false)
	if !c.IsViewingConversation("abc") {
		t.Fatal("expected viewing abc")
	}
	c.SetVisibility("", "", true)
	if c.IsViewingConversation("abc") {
		t.Fatal("clear_conversation should clear active chat")
	}
}
