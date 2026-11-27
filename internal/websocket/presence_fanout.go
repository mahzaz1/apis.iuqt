package websocket

import (
	"context"
	"log"
	"time"

	authrepo "apis.iuqt/internal/modules/auth/repository"
	friendsrepo "apis.iuqt/internal/modules/friends/repository"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// PresenceFanout persists last_seen and notifies friends over WebSocket.
type PresenceFanout struct {
	users   *authrepo.Repository
	friends *friendsrepo.Repository
	hub     *Hub
}

// NewPresenceFanout wires last-seen persistence + friend presence.push.
func NewPresenceFanout(users *authrepo.Repository, friends *friendsrepo.Repository, hub *Hub) *PresenceFanout {
	return &PresenceFanout{users: users, friends: friends, hub: hub}
}

// UserCameOnline notifies friends that the user is online.
func (f *PresenceFanout) UserCameOnline(userID bson.ObjectID) {
	f.broadcast(userID, true, nil)
}

// UserWentOffline stores last_seen_at and notifies friends.
func (f *PresenceFanout) UserWentOffline(userID bson.ObjectID, lastSeenAt time.Time) {
	if f == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if f.users != nil {
		if err := f.users.SetLastSeenAt(ctx, userID, lastSeenAt); err != nil {
			log.Printf("presence set last_seen user=%s: %v", userID.Hex(), err)
		}
	}
	at := lastSeenAt.UTC()
	f.broadcast(userID, false, &at)
}

func (f *PresenceFanout) broadcast(userID bson.ObjectID, online bool, lastSeenAt *time.Time) {
	if f == nil || f.hub == nil || f.friends == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	friendIDs, err := f.friends.ListFriendUserIDs(ctx, userID)
	if err != nil {
		log.Printf("presence list friends user=%s: %v", userID.Hex(), err)
		return
	}
	if len(friendIDs) == 0 {
		return
	}

	var lastSeenStr *string
	if lastSeenAt != nil {
		s := lastSeenAt.UTC().Format(time.RFC3339Nano)
		lastSeenStr = &s
	}
	env, err := NewDataEnvelope(EventPresenceUpdate, PresenceUpdateData{
		UserID:     userID.Hex(),
		Online:     online,
		LastSeenAt: lastSeenStr,
	})
	if err != nil {
		log.Printf("presence encode user=%s: %v", userID.Hex(), err)
		return
	}
	payload, err := EncodeEnvelope(env)
	if err != nil {
		log.Printf("presence encode envelope user=%s: %v", userID.Hex(), err)
		return
	}

	for _, friendID := range friendIDs {
		f.hub.SendToUser(friendID, payload)
	}
}
