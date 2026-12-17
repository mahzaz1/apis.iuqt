package notify

import (
	"context"
	"log"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// MessageDeliveryMarker upgrades message status when device delivery is confirmed.
type MessageDeliveryMarker interface {
	ConfirmPrivateDelivered(ctx context.Context, messageID string) (*DeliveredNotify, error)
	ConfirmGroupDelivered(ctx context.Context, messageID string, recipientID bson.ObjectID) (*DeliveredNotify, error)
}

// DeliveredNotify is enough data to emit message.delivered over WebSocket.
type DeliveredNotify struct {
	ConversationID string
	MessageID      string
	DeliveredAt    time.Time
	UserID         string
	SenderID       string
	Changed        bool
}

// DeliveryNotifier fans out message.delivered to the sender.
type DeliveryNotifier interface {
	NotifyMessageDelivered(n DeliveredNotify)
}

// DeliveryStatusQuerier checks whether JPush reported 送达 for registration IDs.
type DeliveryStatusQuerier interface {
	QueryRegistrationDelivery(ctx context.Context, msgID string, registrationIDs []string) (bool, error)
}

// DeliveryTracker records offline pushes and confirms device 送达.
type DeliveryTracker struct {
	Store    *PendingDeliveryStore
	Status   DeliveryStatusQuerier
	Marker   MessageDeliveryMarker
	Notifier DeliveryNotifier
	Fallback *PushFallbackScheduler
}

// TrackOfflineMessagePush stores pending confirmation after a successful JPush accept.
// One pending row is written per accepted batch so msg_id ↔ RID mapping stays exact (B2).
func (t *DeliveryTracker) TrackOfflineMessagePush(ctx context.Context, recipientID bson.ObjectID, msg ConversationMessageRef, receipt *PushReceipt) {
	if t == nil || t.Store == nil || receipt == nil {
		return
	}
	if msg.MessageID.IsZero() || recipientID.IsZero() {
		return
	}
	batches := receipt.Batches
	if len(batches) == 0 && strings.TrimSpace(receipt.MsgID) != "" && receipt.MsgID != "<nil>" {
		batches = []PushBatchReceipt{{
			MsgID:           strings.TrimSpace(receipt.MsgID),
			RegistrationIDs: append([]string(nil), receipt.RegistrationIDs...),
		}}
	}
	now := time.Now().UTC()
	for _, batch := range batches {
		msgID := strings.TrimSpace(batch.MsgID)
		if msgID == "" || msgID == "<nil>" || len(batch.RegistrationIDs) == 0 {
			continue
		}
		row := PendingDelivery{
			JPushMsgID:      msgID,
			RegistrationIDs: append([]string(nil), batch.RegistrationIDs...),
			MessageID:       msg.MessageID,
			RecipientID:     recipientID,
			ConversationID:  msg.ConversationID,
			Group:           msg.Group,
			CreatedAt:       now,
			NextCheckAt:     now.Add(8 * time.Second),
		}
		if err := t.Store.Insert(ctx, row); err != nil {
			log.Printf("track pending push delivery: %v", err)
		}
	}
}

// ConversationMessageRef identifies the chat message awaiting device delivery.
type ConversationMessageRef struct {
	MessageID      bson.ObjectID
	ConversationID bson.ObjectID
	Group          bool
}

// ConfirmByCallback marks delivered when JPush 送达 callback fires.
// Requires a matched pending provider attempt (B4) — never trusts chat IDs alone.
func (t *DeliveryTracker) ConfirmByCallback(ctx context.Context, messageID, recipientID, jpushMsgID string) {
	if t == nil || t.Marker == nil || t.Store == nil {
		return
	}
	mid, err := bson.ObjectIDFromHex(strings.TrimSpace(messageID))
	if err != nil {
		return
	}
	var rid bson.ObjectID
	if strings.TrimSpace(recipientID) != "" {
		rid, _ = bson.ObjectIDFromHex(strings.TrimSpace(recipientID))
	}
	row, _ := t.Store.FindByMessage(ctx, mid, rid)
	if row == nil {
		log.Printf("jpush callback ignored: no pending attempt message=%s recipient=%s", mid.Hex(), recipientID)
		return
	}
	if jp := strings.TrimSpace(jpushMsgID); jp != "" && row.JPushMsgID != "" && jp != row.JPushMsgID {
		log.Printf("jpush callback ignored: msg_id mismatch pending=%s got=%s", row.JPushMsgID, jp)
		return
	}
	t.applyPending(ctx, *row)
}

func (t *DeliveryTracker) applyPending(ctx context.Context, row PendingDelivery) {
	var n *DeliveredNotify
	var err error
	if row.Group {
		n, err = t.Marker.ConfirmGroupDelivered(ctx, row.MessageID.Hex(), row.RecipientID)
	} else {
		n, err = t.Marker.ConfirmPrivateDelivered(ctx, row.MessageID.Hex())
	}
	if err != nil {
		log.Printf("apply pending delivered: %v", err)
		return
	}
	if n != nil && n.Changed && t.Notifier != nil {
		t.Notifier.NotifyMessageDelivered(*n)
	}
	_ = t.Store.Delete(ctx, row.ID)
	if t.Fallback != nil {
		t.Fallback.Cancel(row.MessageID, row.RecipientID)
	}
}

// PollOnce checks pending JPush deliveries via status API (VIP). Safe if VIP unavailable.
func (t *DeliveryTracker) PollOnce(ctx context.Context) {
	if t == nil || t.Store == nil || t.Status == nil || t.Marker == nil {
		return
	}
	rows, err := t.Store.ListDue(ctx, 40)
	if err != nil {
		log.Printf("list pending push delivery: %v", err)
		return
	}
	for _, row := range rows {
		next := nextPollDelay(row.CheckAttempts)
		_ = t.Store.MarkChecked(ctx, row.ID, next)
		ok, qErr := t.Status.QueryRegistrationDelivery(ctx, row.JPushMsgID, row.RegistrationIDs)
		if qErr != nil {
			// Likely non-VIP, 401/403/429, or transient — keep pending for client ACK / later retry.
			log.Printf("jpush status poll error msg_id=%s: %v", row.JPushMsgID, qErr)
			continue
		}
		if !ok {
			continue
		}
		t.applyPending(ctx, row)
	}
}

func nextPollDelay(attempts int) time.Duration {
	// Bounded backoff so we do not hammer the report API (B4).
	switch {
	case attempts <= 0:
		return 15 * time.Second
	case attempts == 1:
		return 30 * time.Second
	case attempts == 2:
		return 60 * time.Second
	case attempts < 8:
		return 2 * time.Minute
	default:
		return 5 * time.Minute
	}
}

// CancelFallback stops a delayed tray push after authenticated ACK/read.
func (t *DeliveryTracker) CancelFallback(messageID, recipientID bson.ObjectID) {
	if t == nil || t.Fallback == nil {
		return
	}
	t.Fallback.Cancel(messageID, recipientID)
}

// StartDeliveryPoller runs periodic JPush 送达 status checks.
func StartDeliveryPoller(ctx context.Context, tracker *DeliveryTracker, every time.Duration) {
	if tracker == nil || every <= 0 {
		return
	}
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				cctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				tracker.PollOnce(cctx)
				cancel()
			}
		}
	}()
}
