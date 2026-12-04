package model

import (
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestClassifyScope(t *testing.T) {
	t.Parallel()
	if got := ClassifyScope([]string{"PK", "PK"}); got != CallScopeLocal {
		t.Fatalf("same country: got %q", got)
	}
	if got := ClassifyScope([]string{"PK", "CN"}); got != CallScopeInternational {
		t.Fatalf("different countries: got %q", got)
	}
	if got := ClassifyScope(nil); got != CallScopeLocal {
		t.Fatalf("empty: got %q", got)
	}
}

func TestUniqueCountries(t *testing.T) {
	t.Parallel()
	got := UniqueCountries([]string{"PK", "", "CN", "PK"})
	if len(got) != 2 || got[0] != "PK" || got[1] != "CN" {
		t.Fatalf("got %#v", got)
	}
}

func TestCallJoinedCountAndFind(t *testing.T) {
	t.Parallel()
	a := bson.NewObjectID()
	b := bson.NewObjectID()
	call := &Call{
		Participants: []CallParticipant{
			{UserID: a, Status: ParticipantStatusJoined},
			{UserID: b, Status: ParticipantStatusRinging},
		},
	}
	if call.JoinedCount() != 1 {
		t.Fatalf("joined=%d", call.JoinedCount())
	}
	if !call.IsParticipant(a) || call.IsParticipant(bson.NewObjectID()) {
		t.Fatal("IsParticipant mismatch")
	}
	p, ok := call.FindParticipant(b)
	if !ok || p.Status != ParticipantStatusRinging {
		t.Fatal("FindParticipant failed")
	}
}
