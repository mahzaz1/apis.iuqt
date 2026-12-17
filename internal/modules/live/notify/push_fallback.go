package notify

import (
	"context"
	"log"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// DefaultPushFallbackDelay is the ACK grace period before tray push when the
// recipient appeared to be viewing the chat (B3).
const DefaultPushFallbackDelay = 4 * time.Second

// PushFallbackScheduler sends a delayed tray push if delivery is not confirmed.
type PushFallbackScheduler struct {
	Push     PushSender
	Delivery *DeliveryTracker
	Delay    time.Duration

	mu    sync.Mutex
	timers map[string]*time.Timer
}

func fallbackKey(messageID, recipientID bson.ObjectID) string {
	return messageID.Hex() + ":" + recipientID.Hex()
}

// Schedule queues a native push unless Cancel runs first (authenticated ACK/read).
func (s *PushFallbackScheduler) Schedule(recipientID bson.ObjectID, msg ConversationMessageRef, payload PushPayload) {
	if s == nil || s.Push == nil || recipientID.IsZero() || msg.MessageID.IsZero() {
		return
	}
	delay := s.Delay
	if delay <= 0 {
		delay = DefaultPushFallbackDelay
	}
	key := fallbackKey(msg.MessageID, recipientID)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timers == nil {
		s.timers = make(map[string]*time.Timer)
	}
	if old, ok := s.timers[key]; ok {
		old.Stop()
		delete(s.timers, key)
	}

	payloadCopy := payload
	payloadCopy.UserID = recipientID.Hex()
	msgCopy := msg
	rid := recipientID

	t := time.AfterFunc(delay, func() {
		s.mu.Lock()
		delete(s.timers, key)
		s.mu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		var receipt *PushReceipt
		if rs, ok := s.Push.(ReceiptPushSender); ok {
			var err error
			receipt, err = rs.SendToUsersWithReceipt(ctx, []bson.ObjectID{rid}, payloadCopy)
			if err != nil {
				log.Printf("jpush fallback send failed message=%s recipient=%s: %v", msgCopy.MessageID.Hex(), rid.Hex(), err)
				return
			}
		} else {
			if err := s.Push.SendToUsers(ctx, []bson.ObjectID{rid}, payloadCopy); err != nil {
				log.Printf("jpush fallback send failed message=%s recipient=%s: %v", msgCopy.MessageID.Hex(), rid.Hex(), err)
			}
			return
		}
		if s.Delivery != nil {
			s.Delivery.TrackOfflineMessagePush(ctx, rid, msgCopy, receipt)
		}
		log.Printf("jpush fallback fired message=%s recipient=%s outcome=%s", msgCopy.MessageID.Hex(), rid.Hex(), receipt.Outcome)
	})
	s.timers[key] = t
}

// Cancel stops a pending fallback after verified delivery/read evidence.
func (s *PushFallbackScheduler) Cancel(messageID, recipientID bson.ObjectID) {
	if s == nil || messageID.IsZero() {
		return
	}
	key := fallbackKey(messageID, recipientID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.timers[key]; ok {
		t.Stop()
		delete(s.timers, key)
	}
}
