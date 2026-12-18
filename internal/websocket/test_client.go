package websocket

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// NewTestClient builds an in-memory hub client without a network connection (tests/integration).
func NewTestClient(hub *Hub, id string, userID bson.ObjectID, sendBuf chan []byte) *Client {
	if sendBuf == nil {
		sendBuf = make(chan []byte, 8)
	}
	if id == "" {
		id = bson.NewObjectID().Hex()
	}
	return &Client{
		ID:               id,
		UserID:           userID,
		hub:              hub,
		send:             sendBuf,
		done:             make(chan struct{}),
		recentNew:        make(map[string]struct{}),
		appState:         appStateForeground,
		lastVisibilityAt: time.Now().UTC(),
	}
}
