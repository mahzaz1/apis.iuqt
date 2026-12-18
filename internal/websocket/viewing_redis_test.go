package websocket

import (
	"testing"
	"time"

	"apis.iuqt/internal/presence"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestShouldPushMessageUsesRedisViewingAcrossReplicas(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	t.Cleanup(mr.Close)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	viewing := presence.New(rdb, presence.Config{TTL: time.Minute})
	// Replica A has no local sockets; replica B recorded viewing in Redis.
	hubA := NewHubWithPresence(HubOptions{
		Viewing:    viewing,
		InstanceID: "replica-a",
		Heartbeat:  time.Second,
	})
	userID := bson.NewObjectID()
	conv := "conv-shared"
	if err := viewing.SetViewing(t.Context(), userID.Hex(), "conn-on-b", conv); err != nil {
		t.Fatalf("set viewing: %v", err)
	}
	if hubA.ShouldPushMessage(userID, conv) {
		t.Fatal("replica A must suppress push when Redis says user is viewing")
	}
	if !hubA.ShouldPushMessage(userID, "other-conv") {
		t.Fatal("other conversations should still push")
	}
}

func TestShouldPushMessageRedisDownFallsBackLocal(t *testing.T) {
	hub := NewHub()
	userID := bson.NewObjectID()
	// Noop viewing + no local clients → push.
	if !hub.ShouldPushMessage(userID, "c1") {
		t.Fatal("expected push when offline")
	}
}
