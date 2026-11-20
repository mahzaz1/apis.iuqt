package service

import (
	"errors"
	"testing"

	"apis.iuqt/internal/modules/friends/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSendRequestRejectsEmptyReceiver(t *testing.T) {
	t.Parallel()

	svc := &Service{}
	_, err := svc.SendRequest(t.Context(), SendRequestInput{
		SenderID: bson.NewObjectID(),
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestSendRequestRejectsInvalidReceiverID(t *testing.T) {
	t.Parallel()

	svc := &Service{}
	_, err := svc.SendRequest(t.Context(), SendRequestInput{
		SenderID:   bson.NewObjectID(),
		ReceiverID: "not-an-object-id",
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestSendRequestRejectsSelf(t *testing.T) {
	t.Parallel()

	svc := &Service{}
	id := bson.NewObjectID()
	_, err := svc.SendRequest(t.Context(), SendRequestInput{
		SenderID:   id,
		ReceiverID: id.Hex(),
	})
	if !errors.Is(err, ErrSelfRequest) {
		t.Fatalf("expected ErrSelfRequest, got %v", err)
	}
}

func TestParsePagination(t *testing.T) {
	t.Parallel()

	limit, offset, err := parsePagination("", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if limit != defaultFriendsLimit || offset != 0 {
		t.Fatalf("got limit=%d offset=%d", limit, offset)
	}

	limit, offset, err = parsePagination("50", "10")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if limit != 50 || offset != 10 {
		t.Fatalf("got limit=%d offset=%d", limit, offset)
	}

	limit, _, err = parsePagination("999", "0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if limit != maxFriendsLimit {
		t.Fatalf("expected max limit %d, got %d", maxFriendsLimit, limit)
	}

	if _, _, err := parsePagination("0", "0"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for limit=0, got %v", err)
	}
	if _, _, err := parsePagination("10", "-1"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for negative offset, got %v", err)
	}
}

func TestOrderedUserPairStable(t *testing.T) {
	t.Parallel()

	a := bson.ObjectID{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01}
	b := bson.ObjectID{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x02}

	low1, high1 := model.OrderedUserPair(a, b)
	low2, high2 := model.OrderedUserPair(b, a)
	if low1 != low2 || high1 != high2 {
		t.Fatalf("ordered pair not stable: %v/%v vs %v/%v", low1, high1, low2, high2)
	}
	if low1 != a || high1 != b {
		t.Fatalf("unexpected order: low=%v high=%v", low1, high1)
	}
}

func TestIncomingRequestErrorUnwrap(t *testing.T) {
	t.Parallel()

	err := &IncomingRequestError{RequestID: "abc"}
	if !errors.Is(err, ErrIncomingRequestPending) {
		t.Fatal("expected unwrap to ErrIncomingRequestPending")
	}
	if err.RequestID != "abc" {
		t.Fatalf("request id = %q", err.RequestID)
	}
}

func TestOtherUserID(t *testing.T) {
	t.Parallel()

	a := bson.NewObjectID()
	b := bson.NewObjectID()
	fs := model.Friendship{UserLow: a, UserHigh: b}
	if got := otherUserID(fs, a); got != b {
		t.Fatalf("got %v, want %v", got, b)
	}
	if got := otherUserID(fs, b); got != a {
		t.Fatalf("got %v, want %v", got, a)
	}
}
