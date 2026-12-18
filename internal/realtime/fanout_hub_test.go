package realtime

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"apis.iuqt/internal/presence"
	appws "apis.iuqt/internal/websocket"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func setupTwinHubs(t *testing.T) (hubA, hubB *appws.Hub, viewing *presence.Service, cleanup func()) {
	t.Helper()
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	viewing = presence.New(rdb, presence.Config{TTL: time.Minute})

	hubA = appws.NewHubWithPresence(appws.HubOptions{Presence: viewing, Viewing: viewing, InstanceID: "inst-a", Heartbeat: time.Second})
	hubB = appws.NewHubWithPresence(appws.HubOptions{Presence: viewing, Viewing: viewing, InstanceID: "inst-b", Heartbeat: time.Second})

	ctx, cancel := context.WithCancel(context.Background())
	fa := NewFanout(rdb, "inst-a", hubA)
	fb := NewFanout(rdb, "inst-b", hubB)
	hubA.SetFanout(fa)
	hubB.SetFanout(fb)
	fa.StartSubscribe(ctx)
	fb.StartSubscribe(ctx)
	time.Sleep(40 * time.Millisecond)

	cleanup = func() {
		cancel()
		_ = rdb.Close()
		mr.Close()
	}
	return hubA, hubB, viewing, cleanup
}

func newTestClient(t *testing.T, hub *appws.Hub, id string, userID bson.ObjectID) (*appws.Client, chan []byte) {
	t.Helper()
	ch := make(chan []byte, 8)
	c := appws.NewTestClient(hub, id, userID, ch)
	hub.Register(c)
	return c, ch
}

func waitEnvelope(t *testing.T, ch <-chan []byte, wantType string) []byte {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case p := <-ch:
			var env struct {
				Type string `json:"type"`
			}
			if err := json.Unmarshal(p, &env); err != nil {
				continue
			}
			if wantType == "" || env.Type == wantType {
				return p
			}
		case <-deadline:
			t.Fatalf("timeout waiting for %s", wantType)
		}
	}
}

func encodeEvent(t *testing.T, typ string, data any) []byte {
	t.Helper()
	env, err := appws.NewDataEnvelope(typ, data)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := appws.EncodeEnvelope(env)
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func TestCrossInstancePrivateMessageNew(t *testing.T) {
	hubA, hubB, _, cleanup := setupTwinHubs(t)
	defer cleanup()

	userB := bson.NewObjectID()
	_, chB := newTestClient(t, hubB, "b1", userB)

	payload := encodeEvent(t, appws.EventMessageNew, map[string]any{"id": "m1", "conversation_id": "c1"})
	_ = hubA.SendMessageNewToUser(userB, "m1", payload)
	_ = waitEnvelope(t, chB, appws.EventMessageNew)

	_ = hubA.SendMessageNewToUser(userB, "m1", payload)
	select {
	case p := <-chB:
		t.Fatalf("duplicate message.new: %s", p)
	case <-time.After(80 * time.Millisecond):
	}
}

func TestCrossInstanceSameInstanceNoDuplicate(t *testing.T) {
	hubA, _, _, cleanup := setupTwinHubs(t)
	defer cleanup()

	user := bson.NewObjectID()
	_, ch := newTestClient(t, hubA, "a1", user)
	payload := encodeEvent(t, appws.EventMessageDelivered, map[string]any{"message_id": "m1"})
	if n := hubA.SendToUser(user, payload); n != 1 {
		t.Fatalf("local delivered=%d", n)
	}
	_ = waitEnvelope(t, ch, appws.EventMessageDelivered)
	select {
	case p := <-ch:
		t.Fatalf("duplicate same-instance delivery: %s", p)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestCrossInstanceMultiDeviceDifferentInstances(t *testing.T) {
	hubA, hubB, _, cleanup := setupTwinHubs(t)
	defer cleanup()

	user := bson.NewObjectID()
	_, phoneCh := newTestClient(t, hubA, "phone", user)
	_, tabletCh := newTestClient(t, hubB, "tablet", user)
	payload := encodeEvent(t, appws.EventMessageRead, map[string]any{"conversation_id": "c1"})
	_ = hubA.SendToUser(user, payload)
	_ = waitEnvelope(t, phoneCh, appws.EventMessageRead)
	_ = waitEnvelope(t, tabletCh, appws.EventMessageRead)
}

func TestCrossInstanceGroupFriendCallEvents(t *testing.T) {
	hubA, hubB, _, cleanup := setupTwinHubs(t)
	defer cleanup()

	user := bson.NewObjectID()
	_, ch := newTestClient(t, hubB, "u", user)

	cases := []string{
		appws.EventGroupMemberAdded,
		appws.EventFriendRequestReceived,
		appws.EventCallIncoming,
		appws.EventCallEnded,
		appws.EventNotificationClear,
	}
	for _, typ := range cases {
		payload := encodeEvent(t, typ, map[string]any{"conversation_id": "c1", "call_id": "x", "reason": "read"})
		_ = hubA.SendToUser(user, payload)
		_ = waitEnvelope(t, ch, typ)
	}
}

func TestFCMSkippedWhenViewingOnOtherInstance(t *testing.T) {
	hubA, hubB, viewing, cleanup := setupTwinHubs(t)
	defer cleanup()

	userB := bson.NewObjectID()
	conv := "conv-live"
	clientB, _ := newTestClient(t, hubB, "b-view", userB)
	clientB.SetVisibility("foreground", conv, false)
	hubB.SyncViewing(clientB)

	ok, err := viewing.IsViewingConversation(context.Background(), userB.Hex(), conv)
	if err != nil || !ok {
		t.Fatalf("redis viewing not set: ok=%v err=%v", ok, err)
	}
	if hubA.ShouldPushMessage(userB, conv) {
		t.Fatal("instance A must not FCM when B is viewing on instance B")
	}
}

func TestOfflineStillWantsAggregatedPush(t *testing.T) {
	hubA, _, _, cleanup := setupTwinHubs(t)
	defer cleanup()
	if !hubA.ShouldPushMessage(bson.NewObjectID(), "c1") {
		t.Fatal("offline user should still get aggregated FCM")
	}
}

func TestRedisDownLocalDelivery(t *testing.T) {
	hub := appws.NewHub()
	user := bson.NewObjectID()
	_, ch := newTestClient(t, hub, "c", user)
	payload := encodeEvent(t, appws.EventFriendRemoved, map[string]any{"user_id": "x"})
	if n := hub.SendToUser(user, payload); n != 1 {
		t.Fatalf("without fanout, local send=%d", n)
	}
	_ = waitEnvelope(t, ch, appws.EventFriendRemoved)
}
