package presence

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func setupService(t *testing.T, ttl time.Duration) (*Service, *miniredis.Miniredis) {
	t.Helper()
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	t.Cleanup(mr.Close)

	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	if ttl <= 0 {
		ttl = 90 * time.Second
	}
	return New(rdb, Config{TTL: ttl}), mr
}

func TestRegisterAndRemoveConnection(t *testing.T) {
	svc, _ := setupService(t, time.Minute)
	ctx := context.Background()

	err := svc.RegisterConnection(ctx, Connection{
		UserID:           "user1",
		ServerInstanceID: "srv-a",
		ConnectionID:     "conn-1",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	online, err := svc.IsOnline(ctx, "user1")
	if err != nil || !online {
		t.Fatalf("expected online, online=%v err=%v", online, err)
	}

	conns, err := svc.GetConnections(ctx, "user1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if len(conns) != 1 {
		t.Fatalf("expected 1 connection, got %d", len(conns))
	}
	if conns[0].ServerInstanceID != "srv-a" || conns[0].ConnectionID != "conn-1" {
		t.Fatalf("unexpected connection: %+v", conns[0])
	}
	if conns[0].LastSeenAt.IsZero() {
		t.Fatal("expected last_seen_at to be set")
	}

	if err := svc.RemoveConnection(ctx, "user1", "conn-1"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	online, err = svc.IsOnline(ctx, "user1")
	if err != nil || online {
		t.Fatalf("expected offline after remove, online=%v err=%v", online, err)
	}
	conns, err = svc.GetConnections(ctx, "user1")
	if err != nil || len(conns) != 0 {
		t.Fatalf("expected no connections, got %d err=%v", len(conns), err)
	}
}

func TestMultipleConnectionsSameUser(t *testing.T) {
	svc, _ := setupService(t, time.Minute)
	ctx := context.Background()

	for _, id := range []string{"c1", "c2", "c3"} {
		if err := svc.RegisterConnection(ctx, Connection{
			UserID:           "user1",
			ServerInstanceID: "srv-a",
			ConnectionID:     id,
		}); err != nil {
			t.Fatalf("register %s: %v", id, err)
		}
	}

	conns, err := svc.GetConnections(ctx, "user1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if len(conns) != 3 {
		t.Fatalf("expected 3 connections, got %d", len(conns))
	}

	if err := svc.RemoveConnection(ctx, "user1", "c2"); err != nil {
		t.Fatalf("remove: %v", err)
	}

	online, err := svc.IsOnline(ctx, "user1")
	if err != nil || !online {
		t.Fatalf("user should stay online, online=%v err=%v", online, err)
	}
	conns, err = svc.GetConnections(ctx, "user1")
	if err != nil {
		t.Fatalf("get after remove: %v", err)
	}
	if len(conns) != 2 {
		t.Fatalf("expected 2 remaining, got %d", len(conns))
	}
	for _, c := range conns {
		if c.ConnectionID == "c2" {
			t.Fatal("removed connection still present")
		}
	}
}

func TestSameUserDifferentServerInstances(t *testing.T) {
	svc, _ := setupService(t, time.Minute)
	ctx := context.Background()

	if err := svc.RegisterConnection(ctx, Connection{
		UserID: "user1", ServerInstanceID: "srv-east", ConnectionID: "c-east",
	}); err != nil {
		t.Fatalf("register east: %v", err)
	}
	if err := svc.RegisterConnection(ctx, Connection{
		UserID: "user1", ServerInstanceID: "srv-west", ConnectionID: "c-west",
	}); err != nil {
		t.Fatalf("register west: %v", err)
	}

	conns, err := svc.GetConnections(ctx, "user1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if len(conns) != 2 {
		t.Fatalf("expected 2 connections, got %d", len(conns))
	}
	seen := map[string]string{}
	for _, c := range conns {
		seen[c.ConnectionID] = c.ServerInstanceID
	}
	if seen["c-east"] != "srv-east" || seen["c-west"] != "srv-west" {
		t.Fatalf("unexpected instances: %#v", seen)
	}
}

func TestTTLExpiration(t *testing.T) {
	svc, mr := setupService(t, 2*time.Second)
	ctx := context.Background()

	if err := svc.RegisterConnection(ctx, Connection{
		UserID: "user1", ServerInstanceID: "srv-a", ConnectionID: "c1",
	}); err != nil {
		t.Fatalf("register: %v", err)
	}

	online, err := svc.IsOnline(ctx, "user1")
	if err != nil || !online {
		t.Fatalf("expected online before TTL, online=%v err=%v", online, err)
	}

	mr.FastForward(3 * time.Second)

	online, err = svc.IsOnline(ctx, "user1")
	if err != nil || online {
		t.Fatalf("expected offline after TTL, online=%v err=%v", online, err)
	}
	conns, err := svc.GetConnections(ctx, "user1")
	if err != nil || len(conns) != 0 {
		t.Fatalf("expected pruned connections, got %d err=%v", len(conns), err)
	}
}

func TestHeartbeatRefresh(t *testing.T) {
	svc, mr := setupService(t, 3*time.Second)
	ctx := context.Background()

	if err := svc.RegisterConnection(ctx, Connection{
		UserID: "user1", ServerInstanceID: "srv-a", ConnectionID: "c1",
	}); err != nil {
		t.Fatalf("register: %v", err)
	}

	first, err := svc.GetConnections(ctx, "user1")
	if err != nil || len(first) != 1 {
		t.Fatalf("first get: len=%d err=%v", len(first), err)
	}
	firstSeen := first[0].LastSeenAt

	mr.FastForward(2 * time.Second)
	time.Sleep(5 * time.Millisecond)

	if err := svc.RefreshConnection(ctx, "user1", "c1"); err != nil {
		t.Fatalf("refresh: %v", err)
	}

	mr.FastForward(2 * time.Second)

	online, err := svc.IsOnline(ctx, "user1")
	if err != nil || !online {
		t.Fatalf("expected online after refresh, online=%v err=%v", online, err)
	}
	after, err := svc.GetConnections(ctx, "user1")
	if err != nil || len(after) != 1 {
		t.Fatalf("after get: len=%d err=%v", len(after), err)
	}
	if !after[0].LastSeenAt.After(firstSeen) {
		t.Fatalf("expected last_seen_at to advance: before=%v after=%v", firstSeen, after[0].LastSeenAt)
	}
}

func TestOneDisconnectKeepsUserOnline(t *testing.T) {
	svc, _ := setupService(t, time.Minute)
	ctx := context.Background()

	_ = svc.RegisterConnection(ctx, Connection{
		UserID: "user1", ServerInstanceID: "srv-a", ConnectionID: "phone",
	})
	_ = svc.RegisterConnection(ctx, Connection{
		UserID: "user1", ServerInstanceID: "srv-a", ConnectionID: "desktop",
	})

	if err := svc.RemoveConnection(ctx, "user1", "phone"); err != nil {
		t.Fatalf("remove phone: %v", err)
	}

	online, err := svc.IsOnline(ctx, "user1")
	if err != nil || !online {
		t.Fatalf("desktop should keep user online, online=%v err=%v", online, err)
	}
	conns, err := svc.GetConnections(ctx, "user1")
	if err != nil || len(conns) != 1 || conns[0].ConnectionID != "desktop" {
		t.Fatalf("expected only desktop, got %+v err=%v", conns, err)
	}
}

func TestRedisUnavailableNilClient(t *testing.T) {
	svc := New(nil, Config{TTL: time.Minute})
	ctx := context.Background()

	if err := svc.RegisterConnection(ctx, Connection{
		UserID: "u", ServerInstanceID: "s", ConnectionID: "c",
	}); err != nil {
		t.Fatalf("nil client register should no-op: %v", err)
	}
	if err := svc.RefreshConnection(ctx, "u", "c"); err != nil {
		t.Fatalf("nil client refresh should no-op: %v", err)
	}
	if err := svc.RemoveConnection(ctx, "u", "c"); err != nil {
		t.Fatalf("nil client remove should no-op: %v", err)
	}
	online, err := svc.IsOnline(ctx, "u")
	if err != nil || online {
		t.Fatalf("nil client IsOnline: online=%v err=%v", online, err)
	}
}

func TestNoopTracker(t *testing.T) {
	var n Noop
	ctx := context.Background()
	if err := n.RegisterConnection(ctx, Connection{UserID: "u", ServerInstanceID: "s", ConnectionID: "c"}); err != nil {
		t.Fatal(err)
	}
	online, err := n.IsOnline(ctx, "u")
	if err != nil || online {
		t.Fatalf("noop online=%v err=%v", online, err)
	}
}

func TestRedisClosedClientErrorsDoNotPanic(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	svc := New(rdb, Config{TTL: time.Minute})
	ctx := context.Background()

	if err := svc.RegisterConnection(ctx, Connection{
		UserID: "user1", ServerInstanceID: "srv-a", ConnectionID: "c1",
	}); err != nil {
		t.Fatalf("register: %v", err)
	}

	mr.Close()
	_ = rdb.Close()

	err = svc.RegisterConnection(ctx, Connection{
		UserID: "user1", ServerInstanceID: "srv-a", ConnectionID: "c2",
	})
	if err == nil {
		t.Fatal("expected error when redis is closed")
	}
	err = svc.RefreshConnection(ctx, "user1", "c1")
	if err == nil {
		t.Fatal("expected refresh error when redis is closed")
	}
	err = svc.RemoveConnection(ctx, "user1", "c1")
	if err == nil {
		t.Fatal("expected remove error when redis is closed")
	}
	_, err = svc.IsOnline(ctx, "user1")
	if err == nil {
		t.Fatal("expected IsOnline error when redis is closed")
	}
}

func TestConcurrentRegisterAndRemove(t *testing.T) {
	svc, _ := setupService(t, time.Minute)
	ctx := context.Background()
	const n = 40

	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		i := i
		go func() {
			defer wg.Done()
			id := "conn-" + string(rune('a'+i%26)) + "-" + itoa(i)
			_ = svc.RegisterConnection(ctx, Connection{
				UserID: "user1", ServerInstanceID: "srv-a", ConnectionID: id,
			})
			if i%2 == 0 {
				_ = svc.RemoveConnection(ctx, "user1", id)
			}
		}()
	}
	wg.Wait()

	conns, err := svc.GetConnections(ctx, "user1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	// Odd indexes remain registered.
	if len(conns) != n/2 {
		t.Fatalf("expected %d remaining connections, got %d", n/2, len(conns))
	}
	online, err := svc.IsOnline(ctx, "user1")
	if err != nil || !online {
		t.Fatalf("expected online, online=%v err=%v", online, err)
	}
}

func TestRefreshMissingConnectionIsNoop(t *testing.T) {
	svc, _ := setupService(t, time.Minute)
	if err := svc.RefreshConnection(context.Background(), "user1", "missing"); err != nil {
		t.Fatalf("refresh missing should soft no-op: %v", err)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
