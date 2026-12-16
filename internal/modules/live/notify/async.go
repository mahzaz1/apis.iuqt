package notify

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Async delivers a push off the request/WS critical path.
func Async(sender PushSender, userIDs []bson.ObjectID, payload PushPayload) {
	if sender == nil || len(userIDs) == 0 || payload.Type == "" {
		return
	}
	ids := append([]bson.ObjectID(nil), userIDs...)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_ = sender.SendToUsers(ctx, ids, payload)
	}()
}
