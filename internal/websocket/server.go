package websocket

import (
	"net/http"

	"apis.iuqt/pkg/utils"

	"github.com/gorilla/websocket"
	"go.mongodb.org/mongo-driver/v2/bson"
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	// Local development and mobile clients may connect from other origins.
	// Tighten this when browser origin policy is defined for production.
	CheckOrigin: func(r *http.Request) bool { return true },
}

// ServeWS upgrades the HTTP request to a WebSocket and attaches it to the hub.
func ServeWS(hub *Hub, chat ChatService, userID bson.ObjectID, w http.ResponseWriter, r *http.Request) {
	if hub == nil || chat == nil {
		utils.Error(w, http.StatusInternalServerError, "websocket is not configured")
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		// Upgrade already wrote the error response when possible.
		return
	}

	client := NewClient(hub, chat, userID, conn)
	client.Start()
}
