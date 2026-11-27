package websocket

import (
	"context"

	"apis.iuqt/internal/presence"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// OnlineStatus reports whether users are currently connected.
// Prefers Redis presence when available; falls back to this process's hub
// (needed when Redis is down / Noop).
type OnlineStatus struct {
	Hub      *Hub
	Presence presence.Tracker
}

// AreOnline returns a map of userID hex → online for the given IDs.
func (o *OnlineStatus) AreOnline(ctx context.Context, userIDs []bson.ObjectID) map[string]bool {
	out := make(map[string]bool, len(userIDs))
	if len(userIDs) == 0 {
		return out
	}
	for _, id := range userIDs {
		out[id.Hex()] = o.isOnline(ctx, id)
	}
	return out
}

func (o *OnlineStatus) isOnline(ctx context.Context, userID bson.ObjectID) bool {
	if o == nil {
		return false
	}
	if o.Presence != nil {
		online, err := o.Presence.IsOnline(ctx, userID.Hex())
		if err == nil && online {
			return true
		}
	}
	if o.Hub != nil && o.Hub.HasConnection(userID) {
		return true
	}
	return false
}
