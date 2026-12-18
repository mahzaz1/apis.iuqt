package realtime

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
)

const fanoutChannel = "iuqt:realtime:fanout"

// FanoutMessage is a cross-replica WebSocket delivery hint.
// Instances deliver only to locally connected sockets; they never mark ticks.
type FanoutMessage struct {
	OriginInstance string          `json:"origin_instance"`
	UserID         string          `json:"user_id"`
	Payload        json.RawMessage `json:"payload"`
	// MessageID when set: deliver with per-connection message.new dedupe.
	MessageID string `json:"message_id,omitempty"`
}

// LocalDeliverer sends bytes to a user's local WebSocket connections only.
type LocalDeliverer interface {
	DeliverLocal(userID bson.ObjectID, payload []byte, messageID string) int
}

// Fanout publishes and consumes cross-instance WebSocket payloads via Redis Pub/Sub.
type Fanout struct {
	rdb        *redis.Client
	instanceID string
	local      LocalDeliverer
}

// NewFanout creates a Redis-backed fanout bridge. rdb may be nil (local-only publish).
func NewFanout(rdb *redis.Client, instanceID string, local LocalDeliverer) *Fanout {
	return &Fanout{rdb: rdb, instanceID: strings.TrimSpace(instanceID), local: local}
}

// Publish delivers locally and notifies other API instances (generic envelopes).
func (f *Fanout) Publish(ctx context.Context, userID bson.ObjectID, payload []byte) {
	_ = f.PublishEx(ctx, userID, payload, "")
}

// PublishEx delivers locally (and across replicas when Redis is up).
// messageID enables message.new per-connection dedupe on every instance.
// Returns the number of local connections that accepted the payload.
func (f *Fanout) PublishEx(ctx context.Context, userID bson.ObjectID, payload []byte, messageID string) int {
	if f == nil || userID.IsZero() || len(payload) == 0 {
		return 0
	}
	localCount := 0
	if f.local != nil {
		localCount = f.local.DeliverLocal(userID, payload, messageID)
	}
	if f.rdb == nil {
		return localCount
	}
	msg := FanoutMessage{
		OriginInstance: f.instanceID,
		UserID:         userID.Hex(),
		Payload:        append(json.RawMessage(nil), payload...),
		MessageID:      strings.TrimSpace(messageID),
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		log.Printf("realtime fanout marshal: %v", err)
		return localCount
	}
	if ctx == nil {
		ctx = context.Background()
	}
	pubCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := f.rdb.Publish(pubCtx, fanoutChannel, raw).Err(); err != nil {
		log.Printf("realtime fanout publish: %v", err)
	}
	return localCount
}

// StartSubscribe listens for fanout messages until ctx is done.
// Reconnects automatically after Redis/pubsub failures.
func (f *Fanout) StartSubscribe(ctx context.Context) {
	if f == nil || f.rdb == nil || f.local == nil {
		return
	}
	go func() {
		for {
			if ctx.Err() != nil {
				return
			}
			if err := f.subscribeLoop(ctx); err != nil {
				if ctx.Err() != nil {
					return
				}
				log.Printf("realtime fanout subscribe: %v; retrying", err)
				select {
				case <-ctx.Done():
					return
				case <-time.After(2 * time.Second):
				}
			}
		}
	}()
}

func (f *Fanout) subscribeLoop(ctx context.Context) error {
	pubsub := f.rdb.Subscribe(ctx, fanoutChannel)
	defer func() { _ = pubsub.Close() }()

	ch := pubsub.Channel()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg, ok := <-ch:
			if !ok {
				return redis.ErrClosed
			}
			if msg == nil {
				continue
			}
			var fm FanoutMessage
			if err := json.Unmarshal([]byte(msg.Payload), &fm); err != nil {
				log.Printf("realtime fanout decode: %v", err)
				continue
			}
			if fm.OriginInstance != "" && fm.OriginInstance == f.instanceID {
				continue // already delivered locally on publish
			}
			oid, err := bson.ObjectIDFromHex(fm.UserID)
			if err != nil || len(fm.Payload) == 0 {
				continue
			}
			f.local.DeliverLocal(oid, []byte(fm.Payload), fm.MessageID)
		}
	}
}
