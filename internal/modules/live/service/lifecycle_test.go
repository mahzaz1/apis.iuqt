package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	authmodel "apis.iuqt/internal/modules/auth/model"
	chatmodel "apis.iuqt/internal/modules/chat/model"
	"apis.iuqt/internal/modules/live/model"
	"apis.iuqt/internal/modules/live/notify"
	liverepo "apis.iuqt/internal/modules/live/repository"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type fakeGroups struct {
	byID map[string]*chatmodel.Conversation
}

func (f fakeGroups) FindConversationByID(_ context.Context, id bson.ObjectID) (*chatmodel.Conversation, error) {
	return f.byID[id.Hex()], nil
}

type memStore struct {
	mu       sync.Mutex
	byID     map[string]*model.Call
	webhooks map[string]struct{}
}

func newMemStore() *memStore {
	return &memStore{byID: map[string]*model.Call{}, webhooks: map[string]struct{}{}}
}

func (m *memStore) clone(c *model.Call) *model.Call {
	cp := *c
	cp.Participants = append([]model.CallParticipant{}, c.Participants...)
	cp.ParticipantUserIDs = append([]bson.ObjectID{}, c.ParticipantUserIDs...)
	cp.Countries = append([]string{}, c.Countries...)
	return &cp
}

func (m *memStore) Insert(_ context.Context, call *model.Call) (*model.Call, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if call.ClientRequestID != "" {
		for _, existing := range m.byID {
			if existing.CreatedBy == call.CreatedBy && existing.ClientRequestID == call.ClientRequestID {
				return nil, liverepo.ErrDuplicateClientRequest
			}
		}
	}
	m.byID[call.ID.Hex()] = m.clone(call)
	return m.clone(call), nil
}

func (m *memStore) FindByID(_ context.Context, id bson.ObjectID) (*model.Call, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.byID[id.Hex()]
	if c == nil {
		return nil, nil
	}
	return m.clone(c), nil
}

func (m *memStore) FindByClientRequest(_ context.Context, createdBy bson.ObjectID, clientRequestID string) (*model.Call, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.byID {
		if c.CreatedBy == createdBy && c.ClientRequestID == clientRequestID {
			return m.clone(c), nil
		}
	}
	return nil, nil
}

func (m *memStore) FindByRoomName(_ context.Context, roomName string) (*model.Call, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.byID {
		if c.LiveKitRoomName == roomName {
			return m.clone(c), nil
		}
	}
	return nil, nil
}

func (m *memStore) FindActiveForUser(_ context.Context, userID bson.ObjectID) (*model.Call, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.byID {
		if c.Status != model.CallStatusRinging && c.Status != model.CallStatusActive {
			continue
		}
		for _, p := range c.Participants {
			if p.UserID == userID &&
				(p.Status == model.ParticipantStatusRinging || p.Status == model.ParticipantStatusJoined) {
				return m.clone(c), nil
			}
		}
	}
	return nil, nil
}

func (m *memStore) ReplaceIfVersion(_ context.Context, call *model.Call, expectedVersion int) (*model.Call, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur := m.byID[call.ID.Hex()]
	if cur == nil {
		return nil, liverepo.ErrCallNotFound
	}
	if cur.Version != expectedVersion {
		return nil, liverepo.ErrConflict
	}
	call.Version = expectedVersion + 1
	call.UpdatedAt = time.Now().UTC()
	m.byID[call.ID.Hex()] = m.clone(call)
	return m.clone(call), nil
}

func (m *memStore) ListHistory(_ context.Context, userID bson.ObjectID, filter string, limit, offset int64) ([]model.Call, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var all []model.Call
	for _, c := range m.byID {
		match := false
		for _, p := range c.ParticipantUserIDs {
			if p == userID {
				match = true
				break
			}
		}
		if !match {
			continue
		}
		switch filter {
		case "missed":
			if c.EndedReason != model.EndedReasonMissed {
				continue
			}
		case "group":
			if c.Type != model.CallTypeGroup {
				continue
			}
		}
		all = append(all, *m.clone(c))
	}
	total := int64(len(all))
	if offset >= total {
		return []model.Call{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return all[offset:end], total, nil
}

func (m *memStore) ListExpiredRinging(_ context.Context, now time.Time, limit int64) ([]model.Call, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []model.Call
	for _, c := range m.byID {
		if c.RingingExpiresAt.After(now) {
			continue
		}
		match := c.Status == model.CallStatusRinging
		if !match && c.Status == model.CallStatusActive && c.Type == model.CallTypeGroup {
			for _, p := range c.Participants {
				if p.Status == model.ParticipantStatusRinging {
					match = true
					break
				}
			}
		}
		if !match {
			continue
		}
		out = append(out, *m.clone(c))
		if int64(len(out)) >= limit {
			break
		}
	}
	return out, nil
}

func (m *memStore) TryRecordWebhookEvent(_ context.Context, eventID string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if eventID == "" {
		return true, nil
	}
	if _, ok := m.webhooks[eventID]; ok {
		return false, nil
	}
	m.webhooks[eventID] = struct{}{}
	return true, nil
}

func testUsers(a, b bson.ObjectID) fakeUsers {
	return fakeUsers{byID: map[string]*authmodel.User{
		a.Hex(): {ID: a, HomeCountry: "PK", DisplayName: "Alice"},
		b.Hex(): {ID: b, HomeCountry: "CN", DisplayName: "Bob"},
	}}
}

func newTestService(caller, callee bson.ObjectID) (*Service, *memStore, *fakeMedia) {
	store := newMemStore()
	media := &fakeMedia{}
	friends := fakeFriends{friends: map[string]bool{caller.Hex() + ":" + callee.Hex(): true}}
	svc := New(store, testUsers(caller, callee), friends, nil, media, Options{
		RingTimeout: 45 * time.Second,
		TokenTTL:    time.Hour,
		WS:          notify.NoopWS{},
		Push:        notify.NoopPush{},
	})
	return svc, store, media
}

func TestStartAcceptEndPrivateCall(t *testing.T) {
	t.Parallel()
	caller, callee := bson.NewObjectID(), bson.NewObjectID()
	svc, _, media := newTestService(caller, callee)

	started, err := svc.StartPrivateCall(context.Background(), StartPrivateInput{
		CallerID: caller, CalleeID: callee.Hex(), MediaMode: "video",
	})
	if err != nil {
		t.Fatal(err)
	}
	if started.Call.Status != model.CallStatusRinging {
		t.Fatalf("status=%s", started.Call.Status)
	}
	if started.Call.CallScope != model.CallScopeInternational {
		t.Fatalf("scope=%s", started.Call.CallScope)
	}
	if started.LiveKit == nil || started.LiveKit.Token == "" {
		t.Fatal("expected livekit token for caller")
	}
	if media.tokens < 1 {
		t.Fatal("expected mint")
	}

	accepted, err := svc.AcceptCall(context.Background(), callee, started.Call.ID)
	if err != nil {
		t.Fatal(err)
	}
	if accepted.Call.Status != model.CallStatusActive {
		t.Fatalf("status=%s", accepted.Call.Status)
	}

	ended, err := svc.EndCall(context.Background(), caller, started.Call.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ended.Status != model.CallStatusEnded || ended.EndedReason != model.EndedReasonCompleted {
		t.Fatalf("ended=%#v", ended)
	}
}

func TestDeclinePrivateCall(t *testing.T) {
	t.Parallel()
	caller, callee := bson.NewObjectID(), bson.NewObjectID()
	svc, _, _ := newTestService(caller, callee)
	started, err := svc.StartPrivateCall(context.Background(), StartPrivateInput{
		CallerID: caller, CalleeID: callee.Hex(), MediaMode: "voice",
	})
	if err != nil {
		t.Fatal(err)
	}
	declined, err := svc.DeclineCall(context.Background(), callee, started.Call.ID)
	if err != nil {
		t.Fatal(err)
	}
	if declined.EndedReason != model.EndedReasonDeclined {
		t.Fatalf("reason=%s", declined.EndedReason)
	}
}

func TestCancelPrivateCall(t *testing.T) {
	t.Parallel()
	caller, callee := bson.NewObjectID(), bson.NewObjectID()
	svc, _, _ := newTestService(caller, callee)
	started, err := svc.StartPrivateCall(context.Background(), StartPrivateInput{
		CallerID: caller, CalleeID: callee.Hex(), MediaMode: "voice",
	})
	if err != nil {
		t.Fatal(err)
	}
	cancelled, err := svc.CancelCall(context.Background(), caller, started.Call.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.EndedReason != model.EndedReasonCancelled {
		t.Fatalf("reason=%s", cancelled.EndedReason)
	}
}

func TestBusyCallee(t *testing.T) {
	t.Parallel()
	caller, callee := bson.NewObjectID(), bson.NewObjectID()
	svc, _, _ := newTestService(caller, callee)
	other := bson.NewObjectID()
	// Put callee in an active call with another friend mapping — simplify by inserting via first call accept.
	first, err := svc.StartPrivateCall(context.Background(), StartPrivateInput{
		CallerID: caller, CalleeID: callee.Hex(), MediaMode: "voice",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AcceptCall(context.Background(), callee, first.Call.ID); err != nil {
		t.Fatal(err)
	}
	// Third user tries to call busy callee — need friendship with callee.
	friends := fakeFriends{friends: map[string]bool{
		caller.Hex() + ":" + callee.Hex(): true,
		other.Hex() + ":" + callee.Hex():  true,
	}}
	users := fakeUsers{byID: map[string]*authmodel.User{
		caller.Hex(): {ID: caller, HomeCountry: "PK"},
		callee.Hex(): {ID: callee, HomeCountry: "PK"},
		other.Hex():  {ID: other, HomeCountry: "PK"},
	}}
	store := svc.calls.(*memStore)
	media := &fakeMedia{}
	svc2 := New(store, users, friends, nil, media, Options{RingTimeout: 45 * time.Second})
	busyCall, err := svc2.StartPrivateCall(context.Background(), StartPrivateInput{
		CallerID: other, CalleeID: callee.Hex(), MediaMode: "voice",
	})
	if err != nil {
		t.Fatal(err)
	}
	if busyCall.Call.EndedReason != model.EndedReasonBusy {
		t.Fatalf("expected busy, got %#v", busyCall.Call)
	}
}

func TestNotFriendsForbidden(t *testing.T) {
	t.Parallel()
	caller, callee := bson.NewObjectID(), bson.NewObjectID()
	store := newMemStore()
	svc := New(store, testUsers(caller, callee), fakeFriends{}, nil, &fakeMedia{}, Options{})
	_, err := svc.StartPrivateCall(context.Background(), StartPrivateInput{
		CallerID: caller, CalleeID: callee.Hex(), MediaMode: "voice",
	})
	if !errors.Is(err, ErrNotFriends) {
		t.Fatalf("got %v", err)
	}
}

func TestConcurrentAcceptConflict(t *testing.T) {
	t.Parallel()
	caller, callee := bson.NewObjectID(), bson.NewObjectID()
	svc, _, _ := newTestService(caller, callee)
	started, err := svc.StartPrivateCall(context.Background(), StartPrivateInput{
		CallerID: caller, CalleeID: callee.Hex(), MediaMode: "voice",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AcceptCall(context.Background(), callee, started.Call.ID); err != nil {
		t.Fatal(err)
	}
	_, err = svc.DeclineCall(context.Background(), callee, started.Call.ID)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
}

func TestSweepMissed(t *testing.T) {
	t.Parallel()
	caller, callee := bson.NewObjectID(), bson.NewObjectID()
	svc, store, _ := newTestService(caller, callee)
	started, err := svc.StartPrivateCall(context.Background(), StartPrivateInput{
		CallerID: caller, CalleeID: callee.Hex(), MediaMode: "voice",
	})
	if err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	c := store.byID[started.Call.ID]
	c.RingingExpiresAt = time.Now().UTC().Add(-time.Second)
	store.mu.Unlock()
	n, err := svc.SweepMissedCalls(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	got, _ := store.FindByID(context.Background(), mustOID(started.Call.ID))
	if got.EndedReason != model.EndedReasonMissed {
		t.Fatalf("reason=%s", got.EndedReason)
	}
}

func mustOID(hex string) bson.ObjectID {
	id, err := bson.ObjectIDFromHex(hex)
	if err != nil {
		panic(err)
	}
	return id
}

func TestIdempotentStart(t *testing.T) {
	t.Parallel()
	caller, callee := bson.NewObjectID(), bson.NewObjectID()
	svc, _, _ := newTestService(caller, callee)
	a, err := svc.StartPrivateCall(context.Background(), StartPrivateInput{
		CallerID: caller, CalleeID: callee.Hex(), MediaMode: "voice", ClientRequestID: "req-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := svc.StartPrivateCall(context.Background(), StartPrivateInput{
		CallerID: caller, CalleeID: callee.Hex(), MediaMode: "voice", ClientRequestID: "req-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if a.Call.ID != b.Call.ID {
		t.Fatalf("expected same call %s vs %s", a.Call.ID, b.Call.ID)
	}
}

func TestLiveKitUnavailable(t *testing.T) {
	t.Parallel()
	caller, callee := bson.NewObjectID(), bson.NewObjectID()
	svc := New(newMemStore(), testUsers(caller, callee), fakeFriends{friends: map[string]bool{caller.Hex() + ":" + callee.Hex(): true}}, nil, nil, Options{})
	_, err := svc.StartPrivateCall(context.Background(), StartPrivateInput{
		CallerID: caller, CalleeID: callee.Hex(), MediaMode: "voice",
	})
	if !errors.Is(err, ErrLiveKitUnavailable) {
		t.Fatalf("got %v", err)
	}
}

func TestGroupLeaveDoesNotEndWhileOthersRemain(t *testing.T) {
	t.Parallel()
	host, member, other := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	convID := bson.NewObjectID()
	active := true
	groups := fakeGroups{byID: map[string]*chatmodel.Conversation{
		convID.Hex(): {
			ID: convID, Type: chatmodel.ConversationTypeGroup, Active: &active,
			Members: []chatmodel.GroupMember{
				{UserID: host, Role: chatmodel.GroupRoleAdmin},
				{UserID: member, Role: chatmodel.GroupRoleMember},
				{UserID: other, Role: chatmodel.GroupRoleMember},
			},
		},
	}}
	users := fakeUsers{byID: map[string]*authmodel.User{
		host.Hex():   {ID: host, HomeCountry: "PK"},
		member.Hex(): {ID: member, HomeCountry: "CN"},
		other.Hex():  {ID: other, HomeCountry: "US"},
	}}
	store := newMemStore()
	svc := New(store, users, fakeFriends{}, groups, &fakeMedia{}, Options{RingTimeout: time.Minute})

	started, err := svc.StartGroupCall(context.Background(), StartGroupInput{
		ActorID: host, ConversationID: convID.Hex(), MediaMode: "voice",
	})
	if err != nil {
		t.Fatal(err)
	}
	if started.Call.CallScope != model.CallScopeInternational {
		t.Fatalf("scope=%s", started.Call.CallScope)
	}
	if _, err := svc.JoinCall(context.Background(), member, started.Call.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.JoinCall(context.Background(), other, started.Call.ID); err != nil {
		t.Fatal(err)
	}
	// 3 joined → one leave keeps conference between the other two.
	left, err := svc.LeaveCall(context.Background(), host, started.Call.ID)
	if err != nil {
		t.Fatal(err)
	}
	if left.Status != model.CallStatusActive {
		t.Fatalf("leave with 2+ remaining should keep call active, status=%s", left.Status)
	}
	n := 0
	for _, p := range left.Participants {
		if p.Status == model.ParticipantStatusJoined {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("expected 2 joined after leave, got %d", n)
	}

	// 2 joined → leave ends call for both (cannot leave one person alone).
	last, err := svc.LeaveCall(context.Background(), member, started.Call.ID)
	if err != nil {
		t.Fatal(err)
	}
	if last.Status != model.CallStatusEnded {
		t.Fatalf("leave with only 1 remaining should end call, status=%s", last.Status)
	}
}

func TestLeaveWithOnlyTwoJoinedEndsCall(t *testing.T) {
	t.Parallel()
	host, member, other := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	convID := bson.NewObjectID()
	active := true
	groups := fakeGroups{byID: map[string]*chatmodel.Conversation{
		convID.Hex(): {
			ID: convID, Type: chatmodel.ConversationTypeGroup, Active: &active,
			Members: []chatmodel.GroupMember{
				{UserID: host, Role: chatmodel.GroupRoleAdmin},
				{UserID: member, Role: chatmodel.GroupRoleMember},
				{UserID: other, Role: chatmodel.GroupRoleMember},
			},
		},
	}}
	users := fakeUsers{byID: map[string]*authmodel.User{
		host.Hex():   {ID: host, HomeCountry: "PK"},
		member.Hex(): {ID: member, HomeCountry: "CN"},
		other.Hex():  {ID: other, HomeCountry: "US"},
	}}
	svc := New(newMemStore(), users, fakeFriends{}, groups, &fakeMedia{}, Options{RingTimeout: time.Minute})
	started, err := svc.StartGroupCall(context.Background(), StartGroupInput{
		ActorID: host, ConversationID: convID.Hex(), MediaMode: "voice",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.JoinCall(context.Background(), member, started.Call.ID); err != nil {
		t.Fatal(err)
	}
	// Decline the third so only 2 are joined.
	if _, err := svc.DeclineCall(context.Background(), other, started.Call.ID); err != nil {
		t.Fatal(err)
	}
	ended, err := svc.LeaveCall(context.Background(), host, started.Call.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ended.Status != model.CallStatusEnded {
		t.Fatalf("2-person leave must end call, status=%s", ended.Status)
	}
}

// Selecting invitee_ids must ring only that subset — not every active group member.
func TestStartGroupCallInviteeSubset(t *testing.T) {
	t.Parallel()
	host, a, b, c := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	convID := bson.NewObjectID()
	active := true
	groups := fakeGroups{byID: map[string]*chatmodel.Conversation{
		convID.Hex(): {
			ID: convID, Type: chatmodel.ConversationTypeGroup, Active: &active,
			Members: []chatmodel.GroupMember{
				{UserID: host, Role: chatmodel.GroupRoleAdmin},
				{UserID: a, Role: chatmodel.GroupRoleMember},
				{UserID: b, Role: chatmodel.GroupRoleMember},
				{UserID: c, Role: chatmodel.GroupRoleMember},
			},
		},
	}}
	users := fakeUsers{byID: map[string]*authmodel.User{
		host.Hex(): {ID: host, HomeCountry: "PK"},
		a.Hex():    {ID: a, HomeCountry: "PK"},
		b.Hex():    {ID: b, HomeCountry: "PK"},
		c.Hex():    {ID: c, HomeCountry: "PK"},
	}}
	svc := New(newMemStore(), users, fakeFriends{}, groups, &fakeMedia{}, Options{RingTimeout: time.Minute})

	started, err := svc.StartGroupCall(context.Background(), StartGroupInput{
		ActorID: host, ConversationID: convID.Hex(), MediaMode: "video",
		InviteeIDs: []string{a.Hex(), c.Hex()},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(started.Call.Participants) != 3 {
		t.Fatalf("expected host+2 invitees, got %d participants", len(started.Call.Participants))
	}
	statusOf := map[string]string{}
	for _, p := range started.Call.Participants {
		statusOf[p.UserID] = p.Status
	}
	if statusOf[host.Hex()] != model.ParticipantStatusJoined {
		t.Fatalf("host status=%s", statusOf[host.Hex()])
	}
	if statusOf[a.Hex()] != model.ParticipantStatusRinging {
		t.Fatalf("a status=%s", statusOf[a.Hex()])
	}
	if statusOf[c.Hex()] != model.ParticipantStatusRinging {
		t.Fatalf("c status=%s", statusOf[c.Hex()])
	}
	if _, ok := statusOf[b.Hex()]; ok {
		t.Fatal("b was not selected and must not be on the call")
	}

	// Non-invitee cannot join.
	if _, err := svc.JoinCall(context.Background(), b, started.Call.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected forbidden for non-invitee, got %v", err)
	}

	// Omitted invitee_ids still rings everyone else (after ending the subset call).
	if _, err := svc.EndCall(context.Background(), host, started.Call.ID); err != nil {
		t.Fatal(err)
	}
	all, err := svc.StartGroupCall(context.Background(), StartGroupInput{
		ActorID: host, ConversationID: convID.Hex(), MediaMode: "voice",
		ClientRequestID: "broadcast-all",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Call.Participants) != 4 {
		t.Fatalf("broadcast should include host+3 members, got %d", len(all.Call.Participants))
	}
}

func TestGetActiveIncludesTokenWhenJoined(t *testing.T) {
	t.Parallel()
	caller, callee := bson.NewObjectID(), bson.NewObjectID()
	svc, _, _ := newTestService(caller, callee)
	if _, err := svc.StartPrivateCall(context.Background(), StartPrivateInput{
		CallerID: caller, CalleeID: callee.Hex(), MediaMode: "voice",
	}); err != nil {
		t.Fatal(err)
	}
	active, err := svc.GetActiveCall(context.Background(), caller)
	if err != nil || active == nil || active.LiveKit == nil || active.LiveKit.Token == "" {
		t.Fatalf("expected token for joined caller, got %#v err=%v", active, err)
	}
	ringing, err := svc.GetActiveCall(context.Background(), callee)
	if err != nil || ringing == nil || ringing.Call == nil {
		t.Fatalf("expected ringing call for callee, got %#v err=%v", ringing, err)
	}
	if ringing.LiveKit != nil {
		t.Fatal("ringing callee should not receive LiveKit token until accept")
	}
}

func conferenceTestService(caller, callee, third bson.ObjectID) (*Service, *memStore, string) {
	store := newMemStore()
	media := &fakeMedia{}
	friends := fakeFriends{friends: map[string]bool{
		caller.Hex() + ":" + callee.Hex(): true,
		caller.Hex() + ":" + third.Hex():  true,
		callee.Hex() + ":" + third.Hex():  true,
	}}
	users := fakeUsers{byID: map[string]*authmodel.User{
		caller.Hex(): {ID: caller, HomeCountry: "PK", DisplayName: "Alice"},
		callee.Hex(): {ID: callee, HomeCountry: "CN", DisplayName: "Bob"},
		third.Hex():  {ID: third, HomeCountry: "US", DisplayName: "Carol"},
	}}
	svc := New(store, users, friends, nil, media, Options{
		RingTimeout: 45 * time.Second,
		TokenTTL:    time.Hour,
		WS:          notify.NoopWS{},
		Push:        notify.NoopPush{},
	})
	started, err := svc.StartPrivateCall(context.Background(), StartPrivateInput{
		CallerID: caller, CalleeID: callee.Hex(), MediaMode: "voice",
	})
	if err != nil {
		panic(err)
	}
	if _, err := svc.AcceptCall(context.Background(), callee, started.Call.ID); err != nil {
		panic(err)
	}
	return svc, store, started.Call.ID
}

func TestAddParticipantConvertsPrivateToConference(t *testing.T) {
	t.Parallel()
	caller, callee, third := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	svc, store, callID := conferenceTestService(caller, callee, third)

	before, err := store.FindByID(context.Background(), mustOID(callID))
	if err != nil || before == nil {
		t.Fatal(err)
	}
	roomBefore := before.LiveKitRoomName
	if before.Type != model.CallTypePrivate {
		t.Fatalf("precondition type=%s", before.Type)
	}

	updated, err := svc.AddParticipants(context.Background(), AddParticipantsInput{
		ActorID: caller, CallID: callID, UserIDs: []string{third.Hex()},
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Type != model.CallTypePrivate {
		t.Fatalf("expected private until invitee accepts, got %s", updated.Type)
	}
	if updated.LiveKitRoomName != roomBefore {
		t.Fatal("LiveKit room must stay the same so original pair stays connected")
	}
	if updated.ConversationID != nil {
		t.Fatal("ad-hoc conference must not invent a conversation_id")
	}
	if len(updated.Participants) != 3 {
		t.Fatalf("participants=%d", len(updated.Participants))
	}
	var thirdStatus string
	for _, p := range updated.Participants {
		if p.UserID == third.Hex() {
			thirdStatus = p.Status
		}
	}
	if thirdStatus != model.ParticipantStatusRinging {
		t.Fatalf("third status=%s", thirdStatus)
	}

	joined, err := svc.JoinCall(context.Background(), third, callID)
	if err != nil {
		t.Fatal(err)
	}
	if joined.Call.Status != model.CallStatusActive {
		t.Fatalf("status=%s", joined.Call.Status)
	}
	if joined.Call.Type != model.CallTypeGroup {
		t.Fatalf("expected group after invitee accepts, got %s", joined.Call.Type)
	}
	if joined.LiveKit == nil || joined.LiveKit.RoomName != roomBefore {
		t.Fatalf("third should join same room, livekit=%#v", joined.LiveKit)
	}

	// Original caller leaving with 2 others joined keeps the conference.
	left, err := svc.LeaveCall(context.Background(), caller, callID)
	if err != nil {
		t.Fatal(err)
	}
	if left.Status != model.CallStatusActive {
		t.Fatalf("status after host leave=%s", left.Status)
	}
	// Now only 2 remain — next leave ends for both.
	ended, err := svc.LeaveCall(context.Background(), callee, callID)
	if err != nil {
		t.Fatal(err)
	}
	if ended.Status != model.CallStatusEnded {
		t.Fatalf("2-person conference leave should end call, status=%s", ended.Status)
	}
}

func TestAddParticipantWhileRingingRejected(t *testing.T) {
	t.Parallel()
	caller, callee, third := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	store := newMemStore()
	friends := fakeFriends{friends: map[string]bool{
		caller.Hex() + ":" + callee.Hex(): true,
		caller.Hex() + ":" + third.Hex():  true,
	}}
	users := fakeUsers{byID: map[string]*authmodel.User{
		caller.Hex(): {ID: caller, HomeCountry: "PK"},
		callee.Hex(): {ID: callee, HomeCountry: "PK"},
		third.Hex():  {ID: third, HomeCountry: "PK"},
	}}
	svc := New(store, users, friends, nil, &fakeMedia{}, Options{RingTimeout: time.Minute})
	started, err := svc.StartPrivateCall(context.Background(), StartPrivateInput{
		CallerID: caller, CalleeID: callee.Hex(), MediaMode: "voice",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.AddParticipants(context.Background(), AddParticipantsInput{
		ActorID: caller, CallID: started.Call.ID, UserIDs: []string{third.Hex()},
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("expected conflict while ringing, got %v", err)
	}
}

func TestAddParticipantRequiresFriendship(t *testing.T) {
	t.Parallel()
	caller, callee, stranger := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	store := newMemStore()
	friends := fakeFriends{friends: map[string]bool{
		caller.Hex() + ":" + callee.Hex(): true,
	}}
	users := fakeUsers{byID: map[string]*authmodel.User{
		caller.Hex():   {ID: caller, HomeCountry: "PK"},
		callee.Hex():   {ID: callee, HomeCountry: "PK"},
		stranger.Hex(): {ID: stranger, HomeCountry: "PK"},
	}}
	svc := New(store, users, friends, nil, &fakeMedia{}, Options{RingTimeout: time.Minute})
	started, err := svc.StartPrivateCall(context.Background(), StartPrivateInput{
		CallerID: caller, CalleeID: callee.Hex(), MediaMode: "voice",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AcceptCall(context.Background(), callee, started.Call.ID); err != nil {
		t.Fatal(err)
	}
	_, err = svc.AddParticipants(context.Background(), AddParticipantsInput{
		ActorID: caller, CallID: started.Call.ID, UserIDs: []string{stranger.Hex()},
	})
	if !errors.Is(err, ErrNotFriends) {
		t.Fatalf("expected not friends, got %v", err)
	}
	// Pure 1:1 must remain private when add fails.
	got, _ := store.FindByID(context.Background(), mustOID(started.Call.ID))
	if got.Type != model.CallTypePrivate || len(got.Participants) != 2 {
		t.Fatalf("call mutated on failed add: %#v", got)
	}
}

func TestAddParticipantDeclineDoesNotEndConference(t *testing.T) {
	t.Parallel()
	caller, callee, third := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	svc, _, callID := conferenceTestService(caller, callee, third)
	if _, err := svc.AddParticipants(context.Background(), AddParticipantsInput{
		ActorID: caller, CallID: callID, UserIDs: []string{third.Hex()},
	}); err != nil {
		t.Fatal(err)
	}
	declined, err := svc.DeclineCall(context.Background(), third, callID)
	if err != nil {
		t.Fatal(err)
	}
	if declined.Status != model.CallStatusActive {
		t.Fatalf("decline must not end conference, status=%s", declined.Status)
	}
	activeThird, err := svc.GetActiveCall(context.Background(), third)
	if err != nil {
		t.Fatal(err)
	}
	if activeThird != nil {
		t.Fatalf("declined invitee should have no active call, got %#v", activeThird)
	}
}

func TestAddParticipantIdempotentWhenAlreadyRinging(t *testing.T) {
	t.Parallel()
	caller, callee, third := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	svc, _, callID := conferenceTestService(caller, callee, third)
	first, err := svc.AddParticipants(context.Background(), AddParticipantsInput{
		ActorID: caller, CallID: callID, UserIDs: []string{third.Hex()},
	})
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.AddParticipants(context.Background(), AddParticipantsInput{
		ActorID: callee, CallID: callID, UserIDs: []string{third.Hex()},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Participants) != len(first.Participants) {
		t.Fatalf("idempotent add grew participants: %d -> %d", len(first.Participants), len(second.Participants))
	}
}

func TestAddParticipantMarksBusyInvitee(t *testing.T) {
	t.Parallel()
	caller, callee, third, other := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	store := newMemStore()
	friends := fakeFriends{friends: map[string]bool{
		caller.Hex() + ":" + callee.Hex(): true,
		caller.Hex() + ":" + third.Hex():  true,
		third.Hex() + ":" + other.Hex():   true,
	}}
	users := fakeUsers{byID: map[string]*authmodel.User{
		caller.Hex(): {ID: caller, HomeCountry: "PK"},
		callee.Hex(): {ID: callee, HomeCountry: "PK"},
		third.Hex():  {ID: third, HomeCountry: "PK"},
		other.Hex():  {ID: other, HomeCountry: "PK"},
	}}
	svc := New(store, users, friends, nil, &fakeMedia{}, Options{RingTimeout: time.Minute})

	// Put third in their own active private call.
	busyStart, err := svc.StartPrivateCall(context.Background(), StartPrivateInput{
		CallerID: third, CalleeID: other.Hex(), MediaMode: "voice",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AcceptCall(context.Background(), other, busyStart.Call.ID); err != nil {
		t.Fatal(err)
	}

	main, err := svc.StartPrivateCall(context.Background(), StartPrivateInput{
		CallerID: caller, CalleeID: callee.Hex(), MediaMode: "voice",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AcceptCall(context.Background(), callee, main.Call.ID); err != nil {
		t.Fatal(err)
	}
	updated, err := svc.AddParticipants(context.Background(), AddParticipantsInput{
		ActorID: caller, CallID: main.Call.ID, UserIDs: []string{third.Hex()},
	})
	if err != nil {
		t.Fatal(err)
	}
	var status string
	for _, p := range updated.Participants {
		if p.UserID == third.Hex() {
			status = p.Status
		}
	}
	if status != model.ParticipantStatusBusy {
		t.Fatalf("expected busy invitee, got %s", status)
	}
	if updated.Type != model.CallTypePrivate {
		t.Fatalf("busy invite must keep private type, got %s", updated.Type)
	}
}

func TestMidCallDeclineKeepsPrivateUntilAccept(t *testing.T) {
	t.Parallel()
	caller, callee, third := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	svc, _, callID := conferenceTestService(caller, callee, third)
	if _, err := svc.AddParticipants(context.Background(), AddParticipantsInput{
		ActorID: caller, CallID: callID, UserIDs: []string{third.Hex()},
	}); err != nil {
		t.Fatal(err)
	}
	declined, err := svc.DeclineCall(context.Background(), third, callID)
	if err != nil {
		t.Fatal(err)
	}
	if declined.Status != model.CallStatusActive {
		t.Fatalf("decline must not end private call, status=%s", declined.Status)
	}
	if declined.Type != model.CallTypePrivate {
		t.Fatalf("must stay private after decline, type=%s", declined.Type)
	}
}

func TestPrivateEndStillWorksWithoutAdd(t *testing.T) {
	t.Parallel()
	caller, callee := bson.NewObjectID(), bson.NewObjectID()
	svc, _, _ := newTestService(caller, callee)
	started, err := svc.StartPrivateCall(context.Background(), StartPrivateInput{
		CallerID: caller, CalleeID: callee.Hex(), MediaMode: "voice",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AcceptCall(context.Background(), callee, started.Call.ID); err != nil {
		t.Fatal(err)
	}
	// No add → still private end path.
	ended, err := svc.EndCall(context.Background(), callee, started.Call.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ended.Type != model.CallTypePrivate || ended.Status != model.CallStatusEnded {
		t.Fatalf("unexpected %#v", ended)
	}
}
