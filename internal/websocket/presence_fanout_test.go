package websocket

import (
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type recordingObserver struct {
	mu      sync.Mutex
	online  []bson.ObjectID
	offline []bson.ObjectID
}

func (r *recordingObserver) UserCameOnline(userID bson.ObjectID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.online = append(r.online, userID)
}

func (r *recordingObserver) UserWentOffline(userID bson.ObjectID, _ time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.offline = append(r.offline, userID)
}

func TestHubPresenceObserverTransitions(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	obs := &recordingObserver{}
	hub.SetPresenceObserver(obs)

	userID := bson.NewObjectID()
	c1 := &Client{ID: "1", UserID: userID, send: make(chan []byte, 2), done: make(chan struct{})}
	c2 := &Client{ID: "2", UserID: userID, send: make(chan []byte, 2), done: make(chan struct{})}

	hub.Register(c1)
	hub.Register(c2)
	obs.mu.Lock()
	if len(obs.online) != 1 || obs.online[0] != userID {
		obs.mu.Unlock()
		t.Fatalf("expected one online event, got %+v", obs.online)
	}
	obs.mu.Unlock()

	hub.Unregister(c1)
	obs.mu.Lock()
	if len(obs.offline) != 0 {
		obs.mu.Unlock()
		t.Fatalf("should stay online with remaining connection, offline=%+v", obs.offline)
	}
	obs.mu.Unlock()

	hub.Unregister(c2)
	obs.mu.Lock()
	defer obs.mu.Unlock()
	if len(obs.offline) != 1 || obs.offline[0] != userID {
		t.Fatalf("expected one offline event, got %+v", obs.offline)
	}
}
