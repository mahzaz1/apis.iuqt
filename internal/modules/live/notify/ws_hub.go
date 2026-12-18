package notify

import (
	appws "apis.iuqt/internal/websocket"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// HubBridge adapts the chat WebSocket hub for call event fanout.
type HubBridge struct {
	Hub *appws.Hub
}

// NotifyUsers encodes an envelope and delivers it across API replicas (Redis fan-out).
func (b HubBridge) NotifyUsers(userIDs []bson.ObjectID, eventType string, data any) {
	if b.Hub == nil || len(userIDs) == 0 || eventType == "" {
		return
	}
	env, err := appws.NewDataEnvelope(eventType, data)
	if err != nil {
		return
	}
	payload, err := appws.EncodeEnvelope(env)
	if err != nil {
		return
	}
	for _, id := range userIDs {
		_ = b.Hub.SendToUser(id, payload)
	}
}
