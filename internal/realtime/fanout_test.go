package realtime

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type memDeliverer struct {
	mu       sync.Mutex
	payloads map[string][][]byte
	msgIDs   map[string][]string
}

func (m *memDeliverer) DeliverLocal(userID bson.ObjectID, payload []byte, messageID string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.payloads == nil {
		m.payloads = map[string][][]byte{}
	}
	if m.msgIDs == nil {
		m.msgIDs = map[string][]string{}
	}
	key := userID.Hex()
	m.payloads[key] = append(m.payloads[key], append([]byte(nil), payload...))
	m.msgIDs[key] = append(m.msgIDs[key], messageID)
	return 1
}

func (m *memDeliverer) count(userID bson.ObjectID) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.payloads[userID.Hex()])
}

func (m *memDeliverer) lastMessageID(userID bson.ObjectID) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := m.msgIDs[userID.Hex()]
	if len(ids) == 0 {
		return ""
	}
	return ids[len(ids)-1]
}

func TestFanoutPublishLocalAndRemote(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	t.Cleanup(mr.Close)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	localA := &memDeliverer{}
	localB := &memDeliverer{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a := NewFanout(rdb, "instance-a", localA)
	b := NewFanout(rdb, "instance-b", localB)
	b.StartSubscribe(ctx)
	time.Sleep(50 * time.Millisecond)

	user := bson.NewObjectID()
	a.Publish(ctx, user, []byte(`{"type":"message.delivered"}`))

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if localA.count(user) == 1 && localB.count(user) == 1 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("localA=%d localB=%d want 1 each", localA.count(user), localB.count(user))
}

func TestFanoutMessageNewCarriesMessageID(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	t.Cleanup(mr.Close)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	localA := &memDeliverer{}
	localB := &memDeliverer{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a := NewFanout(rdb, "instance-a", localA)
	b := NewFanout(rdb, "instance-b", localB)
	b.StartSubscribe(ctx)
	time.Sleep(50 * time.Millisecond)

	user := bson.NewObjectID()
	a.PublishEx(ctx, user, []byte(`{"type":"message.new"}`), "mid-99")

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if localA.count(user) == 1 && localB.count(user) == 1 &&
			localA.lastMessageID(user) == "mid-99" && localB.lastMessageID(user) == "mid-99" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("A id=%q B id=%q counts A=%d B=%d",
		localA.lastMessageID(user), localB.lastMessageID(user), localA.count(user), localB.count(user))
}

func TestFanoutNoRedisStillLocal(t *testing.T) {
	local := &memDeliverer{}
	f := NewFanout(nil, "a", local)
	user := bson.NewObjectID()
	f.Publish(context.Background(), user, []byte("x"))
	if local.count(user) != 1 {
		t.Fatal("expected local delivery without redis")
	}
}

func TestFanoutOriginSkippedOnSubscribe(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	t.Cleanup(mr.Close)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	local := &memDeliverer{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := NewFanout(rdb, "same", local)
	f.StartSubscribe(ctx)
	time.Sleep(50 * time.Millisecond)

	user := bson.NewObjectID()
	f.Publish(ctx, user, []byte(`{"type":"x"}`))
	time.Sleep(100 * time.Millisecond)
	if local.count(user) != 1 {
		t.Fatalf("origin must deliver once locally, not twice via self-subscribe; got %d", local.count(user))
	}
}
