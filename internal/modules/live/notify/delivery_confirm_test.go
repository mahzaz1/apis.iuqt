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

type fakeStatus struct {
	ok  bool
	err error
}

func (f fakeStatus) QueryRegistrationDelivery(context.Context, string, []string) (bool, error) {
	return f.ok, f.err
}

func TestConfirmByCallbackPrivate(t *testing.T) {
	t.Parallel()
	marker := &fakeMarker{}
	notifier := &fakeNotifier{}
	tracker := &DeliveryTracker{Marker: marker, Notifier: notifier}
	mid := bson.NewObjectID().Hex()
	tracker.ConfirmByCallback(context.Background(), mid, "")
	if marker.privateCalls != 1 || notifier.n != 1 {
		t.Fatalf("privateCalls=%d notifies=%d", marker.privateCalls, notifier.n)
	}
}

func TestConfirmByCallbackGroupFallsBackWhenPrivateNoop(t *testing.T) {
	t.Parallel()
	marker := &fakeMarker{privateNoop: true}
	notifier := &fakeNotifier{}
	tracker := &DeliveryTracker{Marker: marker, Notifier: notifier}
	mid := bson.NewObjectID().Hex()
	uid := bson.NewObjectID()
	tracker.ConfirmByCallback(context.Background(), mid, uid.Hex())
	if marker.privateCalls != 1 || marker.groupCalls != 1 || marker.lastGroupUID != uid || notifier.n != 1 {
		t.Fatalf("private=%d group=%d uid=%s notifies=%d", marker.privateCalls, marker.groupCalls, marker.lastGroupUID.Hex(), notifier.n)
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
