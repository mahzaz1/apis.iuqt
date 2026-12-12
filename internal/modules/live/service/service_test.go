package service

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	authmodel "apis.iuqt/internal/modules/auth/model"
	chatmodel "apis.iuqt/internal/modules/chat/model"
	"apis.iuqt/internal/modules/live/livekit"
	"apis.iuqt/internal/modules/live/model"
	"apis.iuqt/internal/modules/live/notify"

	lkproto "github.com/livekit/protocol/livekit"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type fakeFriends struct {
	friends map[string]bool
	blocked map[string]bool
}

func (f fakeFriends) AreFriends(_ context.Context, a, b bson.ObjectID) (bool, error) {
	key := a.Hex() + ":" + b.Hex()
	key2 := b.Hex() + ":" + a.Hex()
	return f.friends[key] || f.friends[key2], nil
}

func (f fakeFriends) IsBlockedEitherWay(_ context.Context, a, b bson.ObjectID) (bool, error) {
	key := a.Hex() + ":" + b.Hex()
	key2 := b.Hex() + ":" + a.Hex()
	return f.blocked[key] || f.blocked[key2], nil
}

type fakeUsers struct {
	byID map[string]*authmodel.User
}

func (f fakeUsers) FindByID(_ context.Context, id bson.ObjectID) (*authmodel.User, error) {
	return f.byID[id.Hex()], nil
}

func (f fakeUsers) FindByIDs(_ context.Context, ids []bson.ObjectID) ([]*authmodel.User, error) {
	out := make([]*authmodel.User, 0, len(ids))
	for _, id := range ids {
		if u := f.byID[id.Hex()]; u != nil {
			out = append(out, u)
		}
	}
	return out, nil
}

type fakeMedia struct {
	tokens int
	rooms  map[string]bool
}

func (m *fakeMedia) URL() string { return "wss://example.livekit.cloud" }
func (m *fakeMedia) CreateRoom(_ context.Context, roomName string) error {
	if m.rooms == nil {
		m.rooms = map[string]bool{}
	}
	m.rooms[roomName] = true
	return nil
}
func (m *fakeMedia) DeleteRoom(_ context.Context, roomName string) error {
	delete(m.rooms, roomName)
	return nil
}
func (m *fakeMedia) RemoveParticipant(context.Context, string, string) error { return nil }
func (m *fakeMedia) MintToken(livekit.TokenParams) (string, error) {
	m.tokens++
	return "header.payload.sig", nil
}
func (m *fakeMedia) ReceiveWebhook(*http.Request) (*lkproto.WebhookEvent, error) {
	return nil, errors.New("not implemented")
}

type memCalls struct {
	byID     map[string]*model.Call
	byClient map[string]*model.Call
	byRoom   map[string]*model.Call
	active   map[string]*model.Call
}

func newMemCalls() *memCalls {
	return &memCalls{
		byID: map[string]*model.Call{}, byClient: map[string]*model.Call{},
		byRoom: map[string]*model.Call{}, active: map[string]*model.Call{},
	}
}

// The service uses *liverepo.Repository directly, so full private lifecycle
// tests that need Mongo are integration-level. These unit tests cover helpers
// and AuthZ helpers that do not require the repository.

func TestNormalizeMediaMode(t *testing.T) {
	t.Parallel()
	if _, err := normalizeMediaMode("voice"); err != nil {
		t.Fatal(err)
	}
	if _, err := normalizeMediaMode("VIDEO"); err != nil {
		t.Fatal(err)
	}
	if _, err := normalizeMediaMode("fax"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("got %v", err)
	}
}

func TestClassifyViaModel(t *testing.T) {
	t.Parallel()
	if model.ClassifyScope([]string{"PK", "CN"}) != model.CallScopeInternational {
		t.Fatal("expected international")
	}
}

func TestResolveGroupInvitees(t *testing.T) {
	t.Parallel()
	actor := bson.NewObjectID()
	a := bson.NewObjectID()
	b := bson.NewObjectID()
	conv := &chatmodel.Conversation{
		Type: chatmodel.ConversationTypeGroup,
		Members: []chatmodel.GroupMember{
			{UserID: actor, Role: chatmodel.GroupRoleAdmin},
			{UserID: a, Role: chatmodel.GroupRoleMember},
			{UserID: b, Role: chatmodel.GroupRoleMember},
		},
	}
	all, err := resolveGroupInvitees(conv, actor, nil)
	if err != nil || len(all) != 2 {
		t.Fatalf("all invitees: %v %#v", err, all)
	}
	subset, err := resolveGroupInvitees(conv, actor, []string{a.Hex()})
	if err != nil || len(subset) != 1 || subset[0] != a {
		t.Fatalf("subset: %v %#v", err, subset)
	}
	_, err = resolveGroupInvitees(conv, actor, []string{bson.NewObjectID().Hex()})
	if !errors.Is(err, ErrNotGroupMember) {
		t.Fatalf("expected not member, got %v", err)
	}
}

func TestSetDuration(t *testing.T) {
	t.Parallel()
	start := time.Now().UTC()
	end := start.Add(90 * time.Second)
	call := &model.Call{AnsweredAt: &start, EndedAt: &end}
	setDuration(call)
	if call.DurationSeconds == nil || *call.DurationSeconds != 90 {
		t.Fatalf("duration=%v", call.DurationSeconds)
	}
}

func TestFakeMediaMint(t *testing.T) {
	t.Parallel()
	m := &fakeMedia{}
	tok, err := m.MintToken(livekit.TokenParams{Identity: "u", RoomName: "r", CanPublish: true})
	if err != nil || tok == "" {
		t.Fatal(err)
	}
}

func TestNoopNotifiers(t *testing.T) {
	t.Parallel()
	notify.NoopWS{}.NotifyUsers(nil, "call.ended", nil)
	_ = notify.NoopPush{}.SendToUsers(context.Background(), nil, notify.PushPayload{})
}
