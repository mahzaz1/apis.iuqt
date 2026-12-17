package notify

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// PushBatchReceipt ties one provider msg_id to the exact RIDs in that accepted batch.
type PushBatchReceipt struct {
	MsgID           string
	RegistrationIDs []string
}

// PushReceipt is returned after JPush accepts a push request.
// Device delivery is confirmed separately (status poll / callback / client ack).
type PushReceipt struct {
	// MsgID is the first accepted batch id (compat). Prefer Batches for correlation.
	MsgID           string
	RegistrationIDs []string
	Batches         []PushBatchReceipt
	// Outcome describes send result for callers (empty target vs accepted vs failure).
	Outcome PushOutcome
}

// PushOutcome classifies notification send results (B2).
type PushOutcome string

const (
	PushOutcomeAccepted   PushOutcome = "accepted"
	PushOutcomeNoTarget   PushOutcome = "no_target"
	PushOutcomeLookupErr  PushOutcome = "lookup_error"
	PushOutcomePartial    PushOutcome = "partial_failure"
	PushOutcomeFailed     PushOutcome = "failed"
	PushOutcomeSkipped    PushOutcome = "skipped"
)

// ReceiptPushSender can return the JPush msg_id for later delivery confirmation.
type ReceiptPushSender interface {
	PushSender
	SendToUsersWithReceipt(ctx context.Context, userIDs []bson.ObjectID, payload PushPayload) (*PushReceipt, error)
}
