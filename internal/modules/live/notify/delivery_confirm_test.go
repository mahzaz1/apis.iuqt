package notify

import (
	"context"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type fakeMarker struct {
	privateCalls int
	groupCalls   int
	privateNoop  bool
	lastPrivate  string
	lastGroupMsg string
	lastGroupUID bson.ObjectID
}

func (f *fakeMarker) ConfirmPrivateDelivered(ctx context.Context, messageID string) (*DeliveredNotify, error) {
	f.privateCalls++
	f.lastPrivate = messageID
	if f.privateNoop {
		return &DeliveredNotify{Changed: false}, nil
	}
	return &DeliveredNotify{
		ConversationID: "c1",
		MessageID:      messageID,
		DeliveredAt:    time.Now().UTC(),
		UserID:         "u1",
		SenderID:       "s1",
		Changed:        true,
	}, nil
}

func (f *fakeMarker) ConfirmGroupDelivered(ctx context.Context, messageID string, recipientID bson.ObjectID) (*DeliveredNotify, error) {
	f.groupCalls++
	f.lastGroupMsg = messageID
	f.lastGroupUID = recipientID
	return &DeliveredNotify{
		ConversationID: "g1",
		MessageID:      messageID,
		DeliveredAt:    time.Now().UTC(),
		UserID:         recipientID.Hex(),
		SenderID:       "s1",
		Changed:        true,
	}, nil
}

type fakeNotifier struct {
	n int
}

func (f *fakeNotifier) NotifyMessageDelivered(DeliveredNotify) { f.n++ }

func TestConfirmByCallbackRequiresPending(t *testing.T) {
	t.Parallel()
	marker := &fakeMarker{}
	notifier := &fakeNotifier{}
	tracker := &DeliveryTracker{Marker: marker, Notifier: notifier}
	mid := bson.NewObjectID().Hex()
	tracker.ConfirmByCallback(context.Background(), mid, "", "")
	if marker.privateCalls != 0 || notifier.n != 0 {
		t.Fatalf("expected no confirm without pending, private=%d notifies=%d", marker.privateCalls, notifier.n)
	}
}

func TestConfirmByCallbackWithPending(t *testing.T) {
	t.Parallel()
	marker := &fakeMarker{}
	notifier := &fakeNotifier{}
	mid := bson.NewObjectID()
	rid := bson.NewObjectID()
	tracker := &DeliveryTracker{Marker: marker, Notifier: notifier}
	tracker.applyPending(context.Background(), PendingDelivery{
		MessageID:   mid,
		RecipientID: rid,
		Group:       false,
	})
	if marker.privateCalls != 1 || notifier.n != 1 {
		t.Fatalf("privateCalls=%d notifies=%d", marker.privateCalls, notifier.n)
	}
}

func TestConfirmByCallbackGroupPending(t *testing.T) {
	t.Parallel()
	marker := &fakeMarker{privateNoop: true}
	notifier := &fakeNotifier{}
	tracker := &DeliveryTracker{Marker: marker, Notifier: notifier}
	mid := bson.NewObjectID()
	uid := bson.NewObjectID()
	tracker.applyPending(context.Background(), PendingDelivery{
		MessageID: mid, RecipientID: uid, Group: true,
	})
	if marker.groupCalls != 1 || marker.lastGroupUID != uid || notifier.n != 1 {
		t.Fatalf("group=%d uid=%s notifies=%d", marker.groupCalls, marker.lastGroupUID.Hex(), notifier.n)
	}
}

func TestTrackOfflineSkipsEmptyMsgID(t *testing.T) {
	t.Parallel()
	tracker := &DeliveryTracker{}
	tracker.TrackOfflineMessagePush(context.Background(), bson.NewObjectID(), ConversationMessageRef{
		MessageID: bson.NewObjectID(),
	}, &PushReceipt{MsgID: ""})
	// no panic / no store
}

func TestJPushMsgIDLosslessNumber(t *testing.T) {
	t.Parallel()
	raw := []byte(`{"msg_id":9007199254740993}`)
	got := parseJPushMsgID(raw)
	if got != "9007199254740993" {
		t.Fatalf("want exact large id, got %q", got)
	}
}
