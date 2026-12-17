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

type memPending struct {
	rows []PendingDelivery
}

func (m *memPending) Insert(ctx context.Context, row PendingDelivery) error {
	if row.ID.IsZero() {
		row.ID = bson.NewObjectID()
	}
	m.rows = append(m.rows, row)
	return nil
}
func (m *memPending) ListDue(ctx context.Context, limit int64) ([]PendingDelivery, error) {
	return nil, nil
}
func (m *memPending) MarkChecked(ctx context.Context, id bson.ObjectID, nextDelay time.Duration) error {
	return nil
}
func (m *memPending) Delete(ctx context.Context, id bson.ObjectID) error {
	out := m.rows[:0]
	for _, r := range m.rows {
		if r.ID != id {
			out = append(out, r)
		}
	}
	m.rows = out
	return nil
}
func (m *memPending) FindByMessage(ctx context.Context, messageID, recipientID bson.ObjectID) (*PendingDelivery, error) {
	for i := range m.rows {
		r := m.rows[i]
		if r.MessageID != messageID {
			continue
		}
		if !recipientID.IsZero() && r.RecipientID != recipientID {
			continue
		}
		cp := r
		return &cp, nil
	}
	return nil, nil
}
func (m *memPending) FindByJPushMsgID(ctx context.Context, jpushMsgID string, recipientID bson.ObjectID) (*PendingDelivery, error) {
	for i := range m.rows {
		r := m.rows[i]
		if r.JPushMsgID != jpushMsgID {
			continue
		}
		if !recipientID.IsZero() && r.RecipientID != recipientID {
			continue
		}
		cp := r
		return &cp, nil
	}
	return nil, nil
}

type fakeStatusQuerier struct {
	ok  bool
	err error
	n   int
}

func (f *fakeStatusQuerier) QueryRegistrationDelivery(ctx context.Context, msgID string, registrationIDs []string) (bool, error) {
	f.n++
	return f.ok, f.err
}

func TestConfirmByCallbackRequiresPending(t *testing.T) {
	t.Parallel()
	marker := &fakeMarker{}
	notifier := &fakeNotifier{}
	tracker := &DeliveryTracker{Marker: marker, Notifier: notifier, Store: &memPending{}}
	mid := bson.NewObjectID().Hex()
	tracker.ConfirmByCallback(context.Background(), CallbackEvidence{MessageID: mid, CallbackType: 1})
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

func TestConfirmByCallbackRejectsWrongRID(t *testing.T) {
	t.Parallel()
	marker := &fakeMarker{}
	notifier := &fakeNotifier{}
	mid := bson.NewObjectID()
	uid := bson.NewObjectID()
	store := &memPending{rows: []PendingDelivery{{
		ID:              bson.NewObjectID(),
		MessageID:       mid,
		RecipientID:     uid,
		JPushMsgID:      "99",
		RegistrationIDs: []string{"rid-good"},
	}}}
	tracker := &DeliveryTracker{Marker: marker, Notifier: notifier, Store: store}
	tracker.ConfirmByCallback(context.Background(), CallbackEvidence{
		MessageID:       mid.Hex(),
		UserID:          uid.Hex(),
		JPushMsgID:      "99",
		RegistrationIDs: []string{"rid-bad"},
		CallbackType:    1,
	})
	if marker.privateCalls != 0 {
		t.Fatal("wrong RID must not confirm")
	}
}

func TestConfirmByCallbackExactRIDConfirms(t *testing.T) {
	t.Parallel()
	marker := &fakeMarker{}
	notifier := &fakeNotifier{}
	mid := bson.NewObjectID()
	uid := bson.NewObjectID()
	store := &memPending{rows: []PendingDelivery{{
		ID:              bson.NewObjectID(),
		MessageID:       mid,
		RecipientID:     uid,
		JPushMsgID:      "99",
		RegistrationIDs: []string{"rid-good"},
	}}}
	tracker := &DeliveryTracker{Marker: marker, Notifier: notifier, Store: store}
	tracker.ConfirmByCallback(context.Background(), CallbackEvidence{
		MessageID:       mid.Hex(),
		UserID:          uid.Hex(),
		JPushMsgID:      "99",
		RegistrationIDs: []string{"rid-good"},
		CallbackType:    1,
	})
	if marker.privateCalls != 1 || notifier.n != 1 {
		t.Fatalf("expected confirm, private=%d notifies=%d", marker.privateCalls, notifier.n)
	}
}

func TestConfirmByCallbackUsesReportWhenAmbiguous(t *testing.T) {
	t.Parallel()
	marker := &fakeMarker{}
	notifier := &fakeNotifier{}
	status := &fakeStatusQuerier{ok: true}
	mid := bson.NewObjectID()
	uid := bson.NewObjectID()
	store := &memPending{rows: []PendingDelivery{{
		ID:              bson.NewObjectID(),
		MessageID:       mid,
		RecipientID:     uid,
		JPushMsgID:      "99",
		RegistrationIDs: []string{"rid-good"},
	}}}
	tracker := &DeliveryTracker{Marker: marker, Notifier: notifier, Store: store, Status: status}
	// No type/status/RID — must use report lookup.
	tracker.ConfirmByCallback(context.Background(), CallbackEvidence{
		MessageID:  mid.Hex(),
		UserID:     uid.Hex(),
		JPushMsgID: "99",
	})
	if status.n != 1 || marker.privateCalls != 1 {
		t.Fatalf("statusCalls=%d private=%d", status.n, marker.privateCalls)
	}
}

func TestConfirmByCallbackRejectsNonDeliveredStatus(t *testing.T) {
	t.Parallel()
	marker := &fakeMarker{}
	mid := bson.NewObjectID()
	uid := bson.NewObjectID()
	store := &memPending{rows: []PendingDelivery{{
		ID: bson.NewObjectID(), MessageID: mid, RecipientID: uid, JPushMsgID: "99",
		RegistrationIDs: []string{"rid-good"},
	}}}
	tracker := &DeliveryTracker{Marker: marker, Store: store}
	st := 2
	tracker.ConfirmByCallback(context.Background(), CallbackEvidence{
		MessageID: mid.Hex(), UserID: uid.Hex(), JPushMsgID: "99", Status: &st, CallbackType: 1,
		RegistrationIDs: []string{"rid-good"},
	})
	if marker.privateCalls != 0 {
		t.Fatal("non-delivered status must not confirm")
	}
}

func TestTrackOfflineSkipsEmptyMsgID(t *testing.T) {
	t.Parallel()
	tracker := &DeliveryTracker{}
	tracker.TrackOfflineMessagePush(context.Background(), bson.NewObjectID(), ConversationMessageRef{
		MessageID: bson.NewObjectID(),
	}, &PushReceipt{MsgID: ""})
}

func TestJPushMsgIDLosslessNumber(t *testing.T) {
	t.Parallel()
	raw := []byte(`{"msg_id":9007199254740993}`)
	got := parseJPushMsgID(raw)
	if got != "9007199254740993" {
		t.Fatalf("want exact large id, got %q", got)
	}
}

func TestRegistrationOverlap(t *testing.T) {
	t.Parallel()
	if registrationOverlap([]string{"rid-a"}, []string{"rid-b"}) {
		t.Fatal("expected no overlap")
	}
	if !registrationOverlap([]string{"rid-a"}, []string{"rid-a", "rid-b"}) {
		t.Fatal("expected overlap")
	}
}
