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
}

// TrackOfflineMessagePush stores pending confirmation after a successful JPush accept.
func (t *DeliveryTracker) TrackOfflineMessagePush(ctx context.Context, recipientID bson.ObjectID, msg ConversationMessageRef, receipt *PushReceipt) {
	if t == nil || t.Store == nil || receipt == nil || strings.TrimSpace(receipt.MsgID) == "" || receipt.MsgID == "<nil>" {
		return
	}
	if msg.MessageID.IsZero() || recipientID.IsZero() {
		return
	}
	row := PendingDelivery{
		JPushMsgID:      strings.TrimSpace(receipt.MsgID),
		RegistrationIDs: append([]string(nil), receipt.RegistrationIDs...),
		MessageID:       msg.MessageID,
		RecipientID:     recipientID,
		ConversationID:  msg.ConversationID,
		Group:           msg.Group,
		CreatedAt:       time.Now().UTC(),
	}
	if err := t.Store.Insert(ctx, row); err != nil {
		log.Printf("track pending push delivery: %v", err)
	}
}

// ConversationMessageRef identifies the chat message awaiting device delivery.
type ConversationMessageRef struct {
	MessageID      bson.ObjectID
	ConversationID bson.ObjectID
	Group          bool
}

// ConfirmByCallback marks delivered when JPush 送达 callback fires.
func (t *DeliveryTracker) ConfirmByCallback(ctx context.Context, messageID, recipientID string) {
	if t == nil || t.Marker == nil {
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
	if t.Store != nil {
		if row, _ := t.Store.FindByMessage(ctx, mid, rid); row != nil {
			t.applyPending(ctx, *row)
			return
		}
	}
	// No pending row: try private first (filter requires receiver_id), then group receipt.
	t.confirmGroupOrPrivate(ctx, mid, rid)
}

func (t *DeliveryTracker) confirmGroupOrPrivate(ctx context.Context, messageID, recipientID bson.ObjectID) {
	n, err := t.Marker.ConfirmPrivateDelivered(ctx, messageID.Hex())
	if err == nil && n != nil && n.Changed {
		if t.Notifier != nil {
			t.Notifier.NotifyMessageDelivered(*n)
		}
		return
	}
	if recipientID.IsZero() {
		if err != nil {
			log.Printf("confirm private delivered: %v", err)
		}
		return
	}
	n2, err2 := t.Marker.ConfirmGroupDelivered(ctx, messageID.Hex(), recipientID)
	if err2 != nil {
		log.Printf("confirm group delivered: %v", err2)
		return
	}
	if n2 != nil && n2.Changed && t.Notifier != nil {
		t.Notifier.NotifyMessageDelivered(*n2)
	}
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
		_ = t.Store.MarkChecked(ctx, row.ID)
		ok, qErr := t.Status.QueryRegistrationDelivery(ctx, row.JPushMsgID, row.RegistrationIDs)
		if qErr != nil {
			// Likely non-VIP or transient — keep pending for client ack / later retry.
			continue
		}
		if !ok {
			continue
		}
		t.applyPending(ctx, row)
	}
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
