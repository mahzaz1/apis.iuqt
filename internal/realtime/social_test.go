package realtime

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	authmodel "apis.iuqt/internal/modules/auth/model"
	friendsmodel "apis.iuqt/internal/modules/friends/model"
	appws "apis.iuqt/internal/websocket"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type sentEvent struct {
	UserID bson.ObjectID
	Type   string
	Data   []byte
}

type capture struct {
	events []sentEvent
}

func (c *capture) deliver(userID bson.ObjectID, eventType string, data any) {
	raw, err := json.Marshal(data)
	if err != nil {
		panic(err)
	}
	c.events = append(c.events, sentEvent{UserID: userID, Type: eventType, Data: raw})
}

func (c *capture) of(user bson.ObjectID, eventType string) []sentEvent {
	var out []sentEvent
	for _, ev := range c.events {
		if ev.UserID == user && ev.Type == eventType {
			out = append(out, ev)
		}
	}
	return out
}

type fakeFriends struct {
	ids             []bson.ObjectID
	friends         bool
	blockedByOther  bool
	friendshipSince time.Time
}

func (f fakeFriends) ListFriendUserIDs(context.Context, bson.ObjectID) ([]bson.ObjectID, error) {
	return f.ids, nil
}
func (f fakeFriends) AreFriends(context.Context, bson.ObjectID, bson.ObjectID) (bool, error) {
	return f.friends, nil
}
func (f fakeFriends) FindBlockDirection(context.Context, bson.ObjectID, bson.ObjectID) (bool, bool, error) {
	return false, f.blockedByOther, nil
}
func (f fakeFriends) FindFriendship(context.Context, bson.ObjectID, bson.ObjectID) (*friendsmodel.Friendship, error) {
	if f.friendshipSince.IsZero() {
		return nil, nil
	}
	return &friendsmodel.Friendship{CreatedAt: f.friendshipSince}, nil
}

type fakeUsers struct {
	users map[string]*authmodel.User
}

func (f fakeUsers) FindByID(_ context.Context, id bson.ObjectID) (*authmodel.User, error) {
	return f.users[id.Hex()], nil
}

type fakePeers struct {
	ids []bson.ObjectID
}

func (f fakePeers) ListCoParticipantIDs(context.Context, bson.ObjectID) ([]bson.ObjectID, error) {
	return f.ids, nil
}

func TestProfileUpdatedReachesFriendsAndChatPeersOnly(t *testing.T) {
	self := bson.NewObjectID()
	friend := bson.NewObjectID()
	peer := bson.NewObjectID()
	cap := &capture{}
	social := NewSocial(cap.deliver, fakeFriends{ids: []bson.ObjectID{friend, self}}, fakeUsers{}, fakePeers{ids: []bson.ObjectID{peer, friend}})

	name := "Ada"
	user := "ada"
	photo := "/media/a.png"
	social.ProfileUpdated(context.Background(), self, &user, &name, &photo)

	if len(cap.events) != 2 {
		t.Fatalf("events: %d", len(cap.events))
	}
	seen := map[string]bool{}
	for _, ev := range cap.events {
		if ev.Type != appws.EventUserProfileUpdated {
			t.Fatalf("type %s", ev.Type)
		}
		if ev.UserID == self {
			t.Fatal("profile event delivered to self")
		}
		seen[ev.UserID.Hex()] = true
		raw := string(ev.Data)
		for _, secret := range []string{"phone", "email", "gender", "address"} {
			if json.Unmarshal(ev.Data, &map[string]any{}) != nil {
				t.Fatal(secret)
			}
		}
		var payload map[string]any
		if err := json.Unmarshal(ev.Data, &payload); err != nil {
			t.Fatal(err)
		}
		if _, ok := payload["phone_number"]; ok {
			t.Fatalf("private field in %s", raw)
		}
		if _, ok := payload["email"]; ok {
			t.Fatalf("email in %s", raw)
		}
		if _, ok := payload["gender"]; ok {
			t.Fatalf("gender in %s", raw)
		}
		if _, ok := payload["address"]; ok {
			t.Fatalf("address in %s", raw)
		}
		if payload["display_name"] != "Ada" || payload["username"] != "ada" || payload["profile_image"] != "/media/a.png" {
			t.Fatalf("payload %+v", payload)
		}
	}
	if !seen[friend.Hex()] || !seen[peer.Hex()] {
		t.Fatalf("audience %v", seen)
	}
}

func TestRequestReceivedGoesToReceiver(t *testing.T) {
	sender := bson.NewObjectID()
	receiver := bson.NewObjectID()
	cap := &capture{}
	social := NewSocial(cap.deliver, fakeFriends{}, fakeUsers{users: map[string]*authmodel.User{
		sender.Hex(): {ID: sender, Username: "sam", DisplayName: "Sam", PhoneNumber: "555", Email: "s@x.com"},
	}}, fakePeers{})
	created := time.Date(2026, 12, 14, 5, 0, 0, 0, time.UTC)
	social.RequestReceived(context.Background(), sender, receiver, "req1", created)

	got := cap.of(receiver, appws.EventFriendRequestReceived)
	if len(got) != 1 || len(cap.events) != 1 {
		t.Fatalf("events %+v", cap.events)
	}
	var payload RelationEvent
	if err := json.Unmarshal(got[0].Data, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Status != friendsmodel.RelationRequestReceived || payload.CanMessage || payload.CanCall {
		t.Fatalf("%+v", payload)
	}
	if payload.Request == nil || payload.Request.Username == nil || *payload.Request.Username != "sam" {
		t.Fatalf("request %+v", payload.Request)
	}
	if string(got[0].Data) != "" && (contains(got[0].Data, "555") || contains(got[0].Data, "s@x.com")) {
		t.Fatalf("private profile leaked: %s", got[0].Data)
	}
}

func TestRequestAcceptedUnlocksBothSides(t *testing.T) {
	sender := bson.NewObjectID()
	receiver := bson.NewObjectID()
	since := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	cap := &capture{}
	social := NewSocial(cap.deliver, fakeFriends{friends: true, friendshipSince: since}, fakeUsers{users: map[string]*authmodel.User{
		sender.Hex():   {ID: sender, DisplayName: "Sender"},
		receiver.Hex(): {ID: receiver, DisplayName: "Receiver"},
	}}, fakePeers{})
	social.RequestAccepted(context.Background(), sender, receiver, "req9")

	for _, pair := range []struct {
		to     bson.ObjectID
		friend string
	}{
		{sender, "Receiver"},
		{receiver, "Sender"},
	} {
		got := cap.of(pair.to, appws.EventFriendRequestAccepted)
		if len(got) != 1 {
			t.Fatalf("missing accept for %s", pair.to.Hex())
		}
		var payload RelationEvent
		if err := json.Unmarshal(got[0].Data, &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Status != friendsmodel.RelationFriends || !payload.CanMessage || !payload.CanCall {
			t.Fatalf("%+v", payload)
		}
		if payload.Friend == nil || payload.Friend.DisplayName == nil || *payload.Friend.DisplayName != pair.friend {
			t.Fatalf("friend %+v", payload.Friend)
		}
		if !payload.Friend.FriendsSince.Equal(since) {
			t.Fatalf("since %s", payload.Friend.FriendsSince)
		}
	}
}

func TestRequestClosedDropsPendingForTheOtherPerson(t *testing.T) {
	sender := bson.NewObjectID()
	receiver := bson.NewObjectID()
	cap := &capture{}
	social := NewSocial(cap.deliver, fakeFriends{}, fakeUsers{}, fakePeers{})
	social.RequestRejected(sender, receiver, "req2")
	social.RequestCancelled(sender, receiver, "req3")

	rejected := cap.of(sender, appws.EventFriendRequestRejected)
	if len(rejected) != 1 {
		t.Fatal("sender should see reject")
	}
	var payload RelationEvent
	if err := json.Unmarshal(rejected[0].Data, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.UserID != receiver.Hex() || payload.RequestID != "req2" || payload.Status != friendsmodel.RelationNone {
		t.Fatalf("%+v", payload)
	}
	cancelled := cap.of(receiver, appws.EventFriendRequestCancelled)
	if len(cancelled) != 1 {
		t.Fatal("receiver should see cancel")
	}
}

func TestFriendRemovedAndBlock(t *testing.T) {
	actor := bson.NewObjectID()
	other := bson.NewObjectID()
	cap := &capture{}
	social := NewSocial(cap.deliver, fakeFriends{}, fakeUsers{}, fakePeers{})
	social.FriendRemoved(actor, other)
	social.Blocked(actor, other)

	removed := cap.of(other, appws.EventFriendRemoved)
	if len(removed) != 1 {
		t.Fatal("other should lose the friend")
	}
	var gone RelationEvent
	if err := json.Unmarshal(removed[0].Data, &gone); err != nil {
		t.Fatal(err)
	}
	if gone.UserID != actor.Hex() || gone.CanMessage || gone.Status != friendsmodel.RelationNone {
		t.Fatalf("%+v", gone)
	}

	blocked := cap.of(other, appws.EventFriendBlocked)
	if len(blocked) != 1 {
		t.Fatal("blocked user should be notified")
	}
	var victim RelationEvent
	if err := json.Unmarshal(blocked[0].Data, &victim); err != nil {
		t.Fatal(err)
	}
	if victim.Status != friendsmodel.RelationBlockedBy || victim.CanMessage || victim.CanCall {
		t.Fatalf("%+v", victim)
	}
	raw := string(blocked[0].Data)
	if contains(blocked[0].Data, "reason") || containsString(raw, "You blocked") {
		t.Fatalf("block reason leaked: %s", raw)
	}
}

func TestUnblockRestoresMessagingOnlyWhenStillFriends(t *testing.T) {
	actor := bson.NewObjectID()
	other := bson.NewObjectID()

	still := &capture{}
	NewSocial(still.deliver, fakeFriends{friends: true}, fakeUsers{}, fakePeers{}).
		Unblocked(context.Background(), actor, other)
	var open RelationEvent
	if err := json.Unmarshal(still.of(other, appws.EventFriendUnblocked)[0].Data, &open); err != nil {
		t.Fatal(err)
	}
	if open.Status != friendsmodel.RelationFriends || !open.CanMessage || !open.CanCall {
		t.Fatalf("still friends: %+v", open)
	}

	not := &capture{}
	NewSocial(not.deliver, fakeFriends{friends: false}, fakeUsers{}, fakePeers{}).
		Unblocked(context.Background(), actor, other)
	var closed RelationEvent
	if err := json.Unmarshal(not.of(other, appws.EventFriendUnblocked)[0].Data, &closed); err != nil {
		t.Fatal(err)
	}
	if closed.Status != friendsmodel.RelationNone || closed.CanMessage || closed.CanCall {
		t.Fatalf("not friends: %+v", closed)
	}
}

func contains(raw []byte, needle string) bool {
	return containsString(string(raw), needle)
}

func containsString(raw, needle string) bool {
	return len(needle) > 0 && len(raw) >= len(needle) && (raw == needle || len(raw) > 0 && stringIndex(raw, needle))
}

func stringIndex(raw, needle string) bool {
	return len(raw) >= len(needle) && (func() bool {
		for i := 0; i+len(needle) <= len(raw); i++ {
			if raw[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	})()
}
