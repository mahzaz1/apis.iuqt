package notify

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// PushReceipt is returned after JPush accepts a push request.
// Device delivery is confirmed separately (status poll / callback / client ack).
type PushReceipt struct {
	MsgID           string
	RegistrationIDs []string
}

// ReceiptPushSender can return the JPush msg_id for later delivery confirmation.
type ReceiptPushSender interface {
	PushSender
	SendToUsersWithReceipt(ctx context.Context, userIDs []bson.ObjectID, payload PushPayload) (*PushReceipt, error)
}
