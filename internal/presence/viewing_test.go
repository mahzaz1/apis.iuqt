package presence

import (
	"context"
	"testing"
	"time"
)

func TestViewingCrossConnection(t *testing.T) {
	svc, _ := setupService(t, time.Minute)
	ctx := context.Background()

	if err := svc.SetViewing(ctx, "u1", "c1", "convA"); err != nil {
		t.Fatalf("set: %v", err)
	}
	ok, err := svc.IsViewingConversation(ctx, "u1", "convA")
	if err != nil || !ok {
		t.Fatalf("expected viewing convA, ok=%v err=%v", ok, err)
	}
	ok, err = svc.IsViewingConversation(ctx, "u1", "convB")
	if err != nil || ok {
		t.Fatalf("should not view convB")
	}

	// Switch conversation on same connection.
	if err := svc.SetViewing(ctx, "u1", "c1", "convB"); err != nil {
		t.Fatalf("switch: %v", err)
	}
	ok, _ = svc.IsViewingConversation(ctx, "u1", "convA")
	if ok {
		t.Fatal("convA should be cleared after switch")
	}
	ok, _ = svc.IsViewingConversation(ctx, "u1", "convB")
	if !ok {
		t.Fatal("expected viewing convB")
	}

	if err := svc.ClearViewing(ctx, "u1", "c1"); err != nil {
		t.Fatalf("clear: %v", err)
	}
	ok, _ = svc.IsViewingConversation(ctx, "u1", "convB")
	if ok {
		t.Fatal("expected cleared")
	}
}

func TestViewingTTLRefreshAndExpiry(t *testing.T) {
	svc, mr := setupService(t, 2*time.Second)
	ctx := context.Background()
	if err := svc.SetViewing(ctx, "u1", "c1", "convA"); err != nil {
		t.Fatalf("set: %v", err)
	}
	if err := svc.RefreshViewing(ctx, "u1", "c1"); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	mr.FastForward(3 * time.Second)
	ok, err := svc.IsViewingConversation(ctx, "u1", "convA")
	if err != nil {
		t.Fatalf("is viewing: %v", err)
	}
	if ok {
		t.Fatal("expected viewing expired")
	}
}

func TestViewingMultipleConnectionsSameConv(t *testing.T) {
	svc, _ := setupService(t, time.Minute)
	ctx := context.Background()
	_ = svc.SetViewing(ctx, "u1", "phone", "convA")
	_ = svc.SetViewing(ctx, "u1", "tablet", "convA")
	ok, _ := svc.IsViewingConversation(ctx, "u1", "convA")
	if !ok {
		t.Fatal("expected viewing")
	}
	_ = svc.ClearViewing(ctx, "u1", "phone")
	ok, _ = svc.IsViewingConversation(ctx, "u1", "convA")
	if !ok {
		t.Fatal("tablet still viewing")
	}
	_ = svc.ClearViewing(ctx, "u1", "tablet")
	ok, _ = svc.IsViewingConversation(ctx, "u1", "convA")
	if ok {
		t.Fatal("expected no viewers")
	}
}
