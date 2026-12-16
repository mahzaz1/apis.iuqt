package realtime

import (
	"context"
	"log"
	"time"

	authmodel "apis.iuqt/internal/modules/auth/model"
	friendsmodel "apis.iuqt/internal/modules/friends/model"
	"apis.iuqt/internal/modules/live/notify"
	appws "apis.iuqt/internal/websocket"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// FriendsRead loads relationship facts needed to address live events.
type FriendsRead interface {
	ListFriendUserIDs(ctx context.Context, userID bson.ObjectID) ([]bson.ObjectID, error)
	AreFriends(ctx context.Context, userA, userB bson.ObjectID) (bool, error)
	FindBlockDirection(ctx context.Context, actorID, otherID bson.ObjectID) (blockedByMe, blockedByOther bool, err error)
	FindFriendship(ctx context.Context, userA, userB bson.ObjectID) (*friendsmodel.Friendship, error)
}

// UsersRead loads a user so live events can carry a public profile.
type UsersRead interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*authmodel.User, error)
}

// PeersRead lists people who share a chat or group with a user.
type PeersRead interface {
	ListCoParticipantIDs(ctx context.Context, userID bson.ObjectID) ([]bson.ObjectID, error)
}

// DeliverFunc pushes one event to one user's open sockets.
type DeliverFunc func(userID bson.ObjectID, eventType string, data any)

// Social pushes profile and friendship changes over the chat socket.
type Social struct {
	deliver DeliverFunc
	friends FriendsRead
	users   UsersRead
	peers   PeersRead
	push    notify.PushSender
}

// NewSocial wires live profile and friendship notifications.
func NewSocial(deliver DeliverFunc, friends FriendsRead, users UsersRead, peers PeersRead) *Social {
	return &Social{deliver: deliver, friends: friends, users: users, peers: peers}
}

// SetPush attaches background push for friend request / accept.
func (s *Social) SetPush(sender notify.PushSender) {
	if s == nil {
		return
	}
	s.push = sender
}

// PublicProfile is the only profile shape sent on the socket.
type PublicProfile struct {
	UserID       string  `json:"user_id"`
	Username     *string `json:"username"`
	DisplayName  *string `json:"display_name"`
	ProfileImage *string `json:"profile_image"`
}

// FriendCard is a contact row the client can insert without another GET.
type FriendCard struct {
	ID           string    `json:"id"`
	Username     *string   `json:"username"`
	DisplayName  *string   `json:"display_name"`
	ProfileImage *string   `json:"profile_image"`
	FriendsSince time.Time `json:"friends_since"`
}

// RequestCard is a pending request row for the receiver or sender list.
type RequestCard struct {
	ID           string    `json:"id"`
	SenderID     string    `json:"sender_id"`
	ReceiverID   string    `json:"receiver_id"`
	Username     *string   `json:"username"`
	DisplayName  *string   `json:"display_name"`
	ProfileImage *string   `json:"profile_image"`
	CreatedAt    time.Time `json:"created_at"`
}

// RelationEvent updates one peer's relationship on open screens.
type RelationEvent struct {
	UserID     string       `json:"user_id"`
	Status     string       `json:"status"`
	RequestID  string       `json:"request_id,omitempty"`
	CanMessage bool         `json:"can_message"`
	CanCall    bool         `json:"can_call"`
	Request    *RequestCard `json:"request,omitempty"`
	Friend     *FriendCard  `json:"friend,omitempty"`
}

// ContactNicknameUpdated notifies only the owner that their private label for
// targetID changed (or was cleared when nickname is nil). Other users never see it.
func (s *Social) ContactNicknameUpdated(ownerID, targetID bson.ObjectID, nickname *string) {
	if s == nil || ownerID.IsZero() || targetID.IsZero() {
		return
	}
	s.send(ownerID, appws.EventContactNicknameUpdated, map[string]any{
		"user_id":  targetID.Hex(),
		"nickname": nickname,
	})
}

// ProfileUpdated notifies friends and chat peers. Private account fields are omitted.
func (s *Social) ProfileUpdated(ctx context.Context, userID bson.ObjectID, username, displayName, profileImage *string) {
	if s == nil || userID.IsZero() {
		return
	}
	payload := PublicProfile{
		UserID:       userID.Hex(),
		Username:     username,
		DisplayName:  displayName,
		ProfileImage: profileImage,
	}
	for _, id := range s.profileAudience(ctx, userID) {
		s.send(id, appws.EventUserProfileUpdated, payload)
	}
}

// RequestReceived tells the receiver a new request arrived.
func (s *Social) RequestReceived(ctx context.Context, senderID, receiverID bson.ObjectID, requestID string, createdAt time.Time) {
	if s == nil {
		return
	}
	sender := s.publicUser(ctx, senderID)
	card := RequestCard{
		ID:         requestID,
		SenderID:   senderID.Hex(),
		ReceiverID: receiverID.Hex(),
		CreatedAt:  createdAt,
	}
	if sender != nil {
		card.Username = optionalString(sender.Username)
		card.DisplayName = optionalString(sender.DisplayName)
		card.ProfileImage = optionalString(sender.ProfileImage)
	}
	s.send(receiverID, appws.EventFriendRequestReceived, RelationEvent{
		UserID:     senderID.Hex(),
		Status:     friendsmodel.RelationRequestReceived,
		RequestID:  requestID,
		CanMessage: false,
		CanCall:    false,
		Request:    &card,
	})
	notify.Async(s.push, []bson.ObjectID{receiverID}, notify.PushPayload{
		Type:      notify.TypeFriendRequest,
		RequestID: requestID,
		UserID:    senderID.Hex(),
		UserName:  notify.DisplayName(derefString(card.DisplayName), derefString(card.Username)),
	})
}

// RequestAccepted tells both people they are friends and messaging is open.
func (s *Social) RequestAccepted(ctx context.Context, senderID, receiverID bson.ObjectID, requestID string) {
	if s == nil {
		return
	}
	since := time.Now().UTC()
	if s.friends != nil {
		if fs, err := s.friends.FindFriendship(ctx, senderID, receiverID); err == nil && fs != nil && !fs.CreatedAt.IsZero() {
			since = fs.CreatedAt
		}
	}
	s.send(senderID, appws.EventFriendRequestAccepted, s.acceptedEvent(ctx, receiverID, requestID, since))
	s.send(receiverID, appws.EventFriendRequestAccepted, s.acceptedEvent(ctx, senderID, requestID, since))
	// Original sender needs the offline alert; accepter already acted.
	accepterName := ""
	if u := s.publicUser(ctx, receiverID); u != nil {
		accepterName = notify.DisplayName(u.DisplayName, u.Username)
	}
	notify.Async(s.push, []bson.ObjectID{senderID}, notify.PushPayload{
		Type:      notify.TypeFriendAccepted,
		RequestID: requestID,
		UserID:    receiverID.Hex(),
		UserName:  accepterName,
	})
}

// RequestRejected tells both sides the pending request is gone.
func (s *Social) RequestRejected(senderID, receiverID bson.ObjectID, requestID string) {
	s.requestClosed(appws.EventFriendRequestRejected, senderID, receiverID, requestID)
}

// RequestCancelled tells both sides the pending request is gone.
func (s *Social) RequestCancelled(senderID, receiverID bson.ObjectID, requestID string) {
	s.requestClosed(appws.EventFriendRequestCancelled, senderID, receiverID, requestID)
}

// FriendRemoved tells both people the contact is gone and messaging is closed.
func (s *Social) FriendRemoved(actorID, otherID bson.ObjectID) {
	if s == nil {
		return
	}
	s.send(otherID, appws.EventFriendRemoved, RelationEvent{
		UserID:     actorID.Hex(),
		Status:     friendsmodel.RelationNone,
		CanMessage: false,
		CanCall:    false,
	})
	s.send(actorID, appws.EventFriendRemoved, RelationEvent{
		UserID:     otherID.Hex(),
		Status:     friendsmodel.RelationNone,
		CanMessage: false,
		CanCall:    false,
	})
}

// Blocked tells the blocked user that messaging and calls are unavailable.
// The payload uses the existing blocked_by status and does not explain why.
func (s *Social) Blocked(blockerID, blockedID bson.ObjectID) {
	if s == nil {
		return
	}
	s.send(blockedID, appws.EventFriendBlocked, RelationEvent{
		UserID:     blockerID.Hex(),
		Status:     friendsmodel.RelationBlockedBy,
		CanMessage: false,
		CanCall:    false,
	})
	s.send(blockerID, appws.EventFriendBlocked, RelationEvent{
		UserID:     blockedID.Hex(),
		Status:     friendsmodel.RelationBlocked,
		CanMessage: false,
		CanCall:    false,
	})
}

// Unblocked restores messaging only when the two users are still friends
// and neither side still has a block.
func (s *Social) Unblocked(ctx context.Context, actorID, otherID bson.ObjectID) {
	if s == nil {
		return
	}
	friends := false
	otherBlocksActor := false
	if s.friends != nil {
		ok, err := s.friends.AreFriends(ctx, actorID, otherID)
		if err != nil {
			log.Printf("realtime unblock friends %s %s: %v", actorID.Hex(), otherID.Hex(), err)
		} else {
			friends = ok
		}
		_, blockedByOther, err := s.friends.FindBlockDirection(ctx, actorID, otherID)
		if err != nil {
			log.Printf("realtime unblock block %s %s: %v", actorID.Hex(), otherID.Hex(), err)
		} else {
			otherBlocksActor = blockedByOther
		}
	}

	otherStatus := friendsmodel.RelationNone
	otherCan := false
	actorStatus := friendsmodel.RelationNone
	actorCan := false
	switch {
	case otherBlocksActor:
		otherStatus = friendsmodel.RelationBlocked
		actorStatus = friendsmodel.RelationBlockedBy
	case friends:
		otherStatus = friendsmodel.RelationFriends
		actorStatus = friendsmodel.RelationFriends
		otherCan = true
		actorCan = true
	}

	s.send(otherID, appws.EventFriendUnblocked, RelationEvent{
		UserID:     actorID.Hex(),
		Status:     otherStatus,
		CanMessage: otherCan,
		CanCall:    otherCan,
	})
	s.send(actorID, appws.EventFriendUnblocked, RelationEvent{
		UserID:     otherID.Hex(),
		Status:     actorStatus,
		CanMessage: actorCan,
		CanCall:    actorCan,
	})
}

func (s *Social) requestClosed(eventType string, senderID, receiverID bson.ObjectID, requestID string) {
	if s == nil {
		return
	}
	s.send(senderID, eventType, RelationEvent{
		UserID:     receiverID.Hex(),
		Status:     friendsmodel.RelationNone,
		RequestID:  requestID,
		CanMessage: false,
		CanCall:    false,
	})
	s.send(receiverID, eventType, RelationEvent{
		UserID:     senderID.Hex(),
		Status:     friendsmodel.RelationNone,
		RequestID:  requestID,
		CanMessage: false,
		CanCall:    false,
	})
}

func (s *Social) acceptedEvent(ctx context.Context, friendID bson.ObjectID, requestID string, since time.Time) RelationEvent {
	card := FriendCard{ID: friendID.Hex(), FriendsSince: since}
	if user := s.publicUser(ctx, friendID); user != nil {
		card.Username = optionalString(user.Username)
		card.DisplayName = optionalString(user.DisplayName)
		card.ProfileImage = optionalString(user.ProfileImage)
	}
	return RelationEvent{
		UserID:     friendID.Hex(),
		Status:     friendsmodel.RelationFriends,
		RequestID:  requestID,
		CanMessage: true,
		CanCall:    true,
		Friend:     &card,
	}
}

func (s *Social) profileAudience(ctx context.Context, userID bson.ObjectID) []bson.ObjectID {
	seen := map[string]bson.ObjectID{}
	add := func(ids []bson.ObjectID, err error, label string) {
		if err != nil {
			log.Printf("realtime profile %s user=%s: %v", label, userID.Hex(), err)
			return
		}
		for _, id := range ids {
			if id == userID || id.IsZero() {
				continue
			}
			seen[id.Hex()] = id
		}
	}
	if s.friends != nil {
		ids, err := s.friends.ListFriendUserIDs(ctx, userID)
		add(ids, err, "friends")
	}
	if s.peers != nil {
		ids, err := s.peers.ListCoParticipantIDs(ctx, userID)
		add(ids, err, "peers")
	}
	out := make([]bson.ObjectID, 0, len(seen))
	for _, id := range seen {
		out = append(out, id)
	}
	return out
}

func (s *Social) publicUser(ctx context.Context, id bson.ObjectID) *authmodel.User {
	if s == nil || s.users == nil || id.IsZero() {
		return nil
	}
	user, err := s.users.FindByID(ctx, id)
	if err != nil {
		log.Printf("realtime user %s: %v", id.Hex(), err)
		return nil
	}
	return user
}

func (s *Social) send(userID bson.ObjectID, eventType string, data any) {
	if s == nil || s.deliver == nil || userID.IsZero() || eventType == "" {
		return
	}
	s.deliver(userID, eventType, data)
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	v := value
	return &v
}

func derefString(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
