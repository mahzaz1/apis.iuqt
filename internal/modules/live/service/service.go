package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	authmodel "apis.iuqt/internal/modules/auth/model"
	chatmodel "apis.iuqt/internal/modules/chat/model"
	"apis.iuqt/internal/modules/live/livekit"
	"apis.iuqt/internal/modules/live/model"
	"apis.iuqt/internal/modules/live/notify"
	liverepo "apis.iuqt/internal/modules/live/repository"
	appws "apis.iuqt/internal/websocket"

	lkproto "github.com/livekit/protocol/livekit"
	"go.mongodb.org/mongo-driver/v2/bson"
)

const (
	defaultHistoryLimit = int64(20)
	maxHistoryLimit     = int64(100)
)

var (
	ErrInvalidInput         = errors.New("invalid input")
	ErrUserNotFound         = errors.New("user not found")
	ErrNotFriends           = errors.New("users are not friends")
	ErrSelfCall             = errors.New("cannot call yourself")
	ErrCallNotFound         = errors.New("call not found")
	ErrForbidden            = errors.New("forbidden")
	ErrConflict             = errors.New("call state conflict")
	ErrBusy                 = errors.New("user is busy")
	ErrLiveKitUnavailable   = errors.New("livekit is unavailable")
	ErrConversationNotFound = errors.New("conversation not found")
	ErrNotGroupMember       = errors.New("not an active group member")
)

// FriendshipChecker reports friendship and block state.
type FriendshipChecker interface {
	AreFriends(ctx context.Context, userA, userB bson.ObjectID) (bool, error)
	IsBlockedEitherWay(ctx context.Context, userA, userB bson.ObjectID) (bool, error)
}

// GroupLookup loads group conversations for membership checks.
type GroupLookup interface {
	FindConversationByID(ctx context.Context, id bson.ObjectID) (*chatmodel.Conversation, error)
}

// UserLookup loads user profiles.
type UserLookup interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*authmodel.User, error)
	FindByIDs(ctx context.Context, ids []bson.ObjectID) ([]*authmodel.User, error)
}

// CallStore persists call documents.
type CallStore interface {
	Insert(ctx context.Context, call *model.Call) (*model.Call, error)
	FindByID(ctx context.Context, id bson.ObjectID) (*model.Call, error)
	FindByClientRequest(ctx context.Context, createdBy bson.ObjectID, clientRequestID string) (*model.Call, error)
	FindByRoomName(ctx context.Context, roomName string) (*model.Call, error)
	FindActiveForUser(ctx context.Context, userID bson.ObjectID) (*model.Call, error)
	ReplaceIfVersion(ctx context.Context, call *model.Call, expectedVersion int) (*model.Call, error)
	ListHistory(ctx context.Context, userID bson.ObjectID, filter string, limit, offset int64) ([]model.Call, int64, error)
	ListExpiredRinging(ctx context.Context, now time.Time, limit int64) ([]model.Call, error)
	TryRecordWebhookEvent(ctx context.Context, eventID string) (bool, error)
}

// MediaRoom abstracts LiveKit room/token operations for tests.
type MediaRoom interface {
	URL() string
	CreateRoom(ctx context.Context, roomName string) error
	DeleteRoom(ctx context.Context, roomName string) error
	RemoveParticipant(ctx context.Context, roomName, identity string) error
	MintToken(params livekit.TokenParams) (string, error)
	ReceiveWebhook(r *http.Request) (*lkproto.WebhookEvent, error)
}

// Service holds call business logic.
type Service struct {
	calls      CallStore
	users      UserLookup
	friends    FriendshipChecker
	groups     GroupLookup
	media      MediaRoom
	ws         notify.WSNotifier
	push       notify.PushSender
	ringTTL    time.Duration
	tokenTTL   time.Duration
	disconnect time.Duration
}

// Options configures the call service.
type Options struct {
	RingTimeout     time.Duration
	TokenTTL        time.Duration
	DisconnectGrace time.Duration
	WS              notify.WSNotifier
	Push            notify.PushSender
}

// New creates a call service. media may be nil (returns LiveKit unavailable on start).
func New(
	calls CallStore,
	users UserLookup,
	friends FriendshipChecker,
	groups GroupLookup,
	media MediaRoom,
	opts Options,
) *Service {
	if opts.RingTimeout <= 0 {
		opts.RingTimeout = 45 * time.Second
	}
	if opts.TokenTTL <= 0 {
		opts.TokenTTL = time.Hour
	}
	if opts.WS == nil {
		opts.WS = notify.NoopWS{}
	}
	if opts.Push == nil {
		opts.Push = notify.NoopPush{}
	}
	return &Service{
		calls:      calls,
		users:      users,
		friends:    friends,
		groups:     groups,
		media:      media,
		ws:         opts.WS,
		push:       opts.Push,
		ringTTL:    opts.RingTimeout,
		tokenTTL:   opts.TokenTTL,
		disconnect: opts.DisconnectGrace,
	}
}

// LiveKitInfo is returned with call actions that require media connect.
type LiveKitInfo struct {
	URL      string `json:"url"`
	Token    string `json:"token"`
	RoomName string `json:"room_name"`
}

// ParticipantResponse is API participant info with optional profile.
type ParticipantResponse struct {
	UserID          string     `json:"user_id"`
	Role            string     `json:"role"`
	Status          string     `json:"status"`
	HomeCountry     string     `json:"home_country"`
	LiveKitIdentity string     `json:"livekit_identity"`
	Username        *string    `json:"username,omitempty"`
	DisplayName     *string    `json:"display_name,omitempty"`
	ProfileImage    *string    `json:"profile_image,omitempty"`
	InvitedAt       time.Time  `json:"invited_at"`
	JoinedAt        *time.Time `json:"joined_at,omitempty"`
	LeftAt          *time.Time `json:"left_at,omitempty"`
}

// CallResponse is the public call document.
type CallResponse struct {
	ID               string                `json:"id"`
	Type             string                `json:"type"`
	MediaMode        string                `json:"media_mode"`
	CallScope        string                `json:"call_scope"`
	Status           string                `json:"status"`
	EndedReason      string                `json:"ended_reason,omitempty"`
	ConversationID   *string               `json:"conversation_id,omitempty"`
	CreatedBy        string                `json:"created_by"`
	Participants     []ParticipantResponse `json:"participants"`
	Countries        []string              `json:"countries"`
	LiveKitRoomName  string                `json:"livekit_room_name"`
	RingingExpiresAt *time.Time            `json:"ringing_expires_at,omitempty"`
	AnsweredAt       *time.Time            `json:"answered_at,omitempty"`
	EndedAt          *time.Time            `json:"ended_at,omitempty"`
	DurationSeconds  *int                  `json:"duration_seconds,omitempty"`
	CreatedAt        time.Time             `json:"created_at"`
	UpdatedAt        time.Time             `json:"updated_at"`
}

// CallActionResponse wraps call + optional LiveKit credentials for the actor.
type CallActionResponse struct {
	Call    *CallResponse `json:"call"`
	LiveKit *LiveKitInfo  `json:"livekit,omitempty"`
}

// HistoryResponse is paginated call history.
type HistoryResponse struct {
	Items  []CallResponse `json:"items"`
	Limit  int64          `json:"limit"`
	Offset int64          `json:"offset"`
	Total  int64          `json:"total"`
}

// StartPrivateInput starts a 1:1 call.
type StartPrivateInput struct {
	CallerID        bson.ObjectID
	CalleeID        string
	MediaMode       string
	ClientRequestID string
}

// StartGroupInput starts a group call.
type StartGroupInput struct {
	ActorID         bson.ObjectID
	ConversationID  string
	MediaMode       string
	InviteeIDs      []string
	ClientRequestID string
}

// SignalInput relays mute/camera UI state.
type SignalInput struct {
	ActorID bson.ObjectID
	CallID  string
	Muted   *bool
	Camera  *bool
}

// AddParticipantsInput invites users into an active call (WhatsApp-style
// private → conference, or extra invitees on an existing group call).
type AddParticipantsInput struct {
	ActorID bson.ObjectID
	CallID  string
	UserIDs []string
}

// StartPrivateCall creates a private ringing call and LiveKit room.
func (s *Service) StartPrivateCall(ctx context.Context, in StartPrivateInput) (*CallActionResponse, error) {
	if s.media == nil {
		return nil, ErrLiveKitUnavailable
	}
	mediaMode, err := normalizeMediaMode(in.MediaMode)
	if err != nil {
		return nil, err
	}
	calleeID, err := parseObjectID(in.CalleeID, "callee_id")
	if err != nil {
		return nil, err
	}
	if calleeID == in.CallerID {
		return nil, ErrSelfCall
	}

	if existing, err := s.idempotentStart(ctx, in.CallerID, in.ClientRequestID); err != nil {
		return nil, err
	} else if existing != nil {
		return s.actionWithToken(ctx, existing, in.CallerID)
	}

	caller, err := s.requireUser(ctx, in.CallerID)
	if err != nil {
		return nil, err
	}
	callee, err := s.requireUser(ctx, calleeID)
	if err != nil {
		return nil, err
	}
	blocked, err := s.friends.IsBlockedEitherWay(ctx, in.CallerID, calleeID)
	if err != nil {
		return nil, err
	}
	if blocked {
		return nil, ErrNotFriends
	}
	friends, err := s.friends.AreFriends(ctx, in.CallerID, calleeID)
	if err != nil {
		return nil, err
	}
	if !friends {
		return nil, ErrNotFriends
	}

	if busy, err := s.userBusy(ctx, in.CallerID); err != nil {
		return nil, err
	} else if busy {
		return nil, ErrBusy
	}
	calleeBusy, err := s.userBusy(ctx, calleeID)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	callID := bson.NewObjectID()
	room := livekit.PrivateRoomName(callID.Hex())
	countries := model.UniqueCountries([]string{caller.HomeCountry, callee.HomeCountry})
	call := &model.Call{
		ID:                 callID,
		Type:               model.CallTypePrivate,
		MediaMode:          mediaMode,
		CallScope:          model.ClassifyScope(countries),
		Status:             model.CallStatusRinging,
		CreatedBy:          in.CallerID,
		ParticipantUserIDs: []bson.ObjectID{in.CallerID, calleeID},
		Countries:          countries,
		Participants: []model.CallParticipant{
			{
				UserID: in.CallerID, Role: model.ParticipantRoleCaller, Status: model.ParticipantStatusJoined,
				HomeCountry: caller.HomeCountry, LiveKitIdentity: in.CallerID.Hex(), InvitedAt: now, JoinedAt: &now,
			},
			{
				UserID: calleeID, Role: model.ParticipantRoleCallee, Status: model.ParticipantStatusRinging,
				HomeCountry: callee.HomeCountry, LiveKitIdentity: calleeID.Hex(), InvitedAt: now,
			},
		},
		LiveKitRoomName:  room,
		LiveKitConfigID:  model.DefaultLiveKitConfigID,
		ClientRequestID:  strings.TrimSpace(in.ClientRequestID),
		RingingExpiresAt: now.Add(s.ringTTL),
		CreatedAt:        now,
		UpdatedAt:        now,
		Version:          1,
	}

	if calleeBusy {
		call.Status = model.CallStatusEnded
		call.EndedReason = model.EndedReasonBusy
		call.EndedAt = &now
		call.Participants[1].Status = model.ParticipantStatusBusy
		if _, err := s.calls.Insert(ctx, call); err != nil {
			return nil, err
		}
		s.emit(call, appws.EventCallBusy, []bson.ObjectID{in.CallerID}, callPayload(call, caller))
		return &CallActionResponse{Call: s.toCallResponse(ctx, call)}, nil
	}

	if err := s.media.CreateRoom(ctx, room); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrLiveKitUnavailable, err)
	}
	if _, err := s.calls.Insert(ctx, call); err != nil {
		_ = s.media.DeleteRoom(ctx, room)
		if errors.Is(err, liverepo.ErrDuplicateClientRequest) {
			if existing, e2 := s.idempotentStart(ctx, in.CallerID, in.ClientRequestID); e2 == nil && existing != nil {
				return s.actionWithToken(ctx, existing, in.CallerID)
			}
		}
		return nil, err
	}

	s.emit(call, appws.EventCallRinging, []bson.ObjectID{in.CallerID}, callPayload(call, caller))
	s.emit(call, appws.EventCallIncoming, []bson.ObjectID{calleeID}, incomingPayload(call, caller))
	s.pushAsync([]bson.ObjectID{calleeID}, notify.PushPayload{
		Type: "incoming_call", CallID: call.ID.Hex(), MediaMode: mediaMode, CallType: model.CallTypePrivate,
		CallerID: caller.ID.Hex(), CallerName: displayOf(caller), RingingExpiresAt: call.RingingExpiresAt.Format(time.RFC3339),
	})
	return s.actionWithToken(ctx, call, in.CallerID)
}

// StartGroupCall creates a group call for an active group conversation.
func (s *Service) StartGroupCall(ctx context.Context, in StartGroupInput) (*CallActionResponse, error) {
	if s.media == nil {
		return nil, ErrLiveKitUnavailable
	}
	mediaMode, err := normalizeMediaMode(in.MediaMode)
	if err != nil {
		return nil, err
	}
	convID, err := parseObjectID(in.ConversationID, "conversation_id")
	if err != nil {
		return nil, err
	}
	if existing, err := s.idempotentStart(ctx, in.ActorID, in.ClientRequestID); err != nil {
		return nil, err
	} else if existing != nil {
		return s.actionWithToken(ctx, existing, in.ActorID)
	}
	if s.groups == nil {
		return nil, ErrConversationNotFound
	}
	conv, err := s.groups.FindConversationByID(ctx, convID)
	if err != nil {
		return nil, err
	}
	if conv == nil || conv.Type != chatmodel.ConversationTypeGroup {
		return nil, ErrConversationNotFound
	}
	if !conv.IsActive() || !conv.IsActiveMember(in.ActorID) {
		return nil, ErrNotGroupMember
	}
	if busy, err := s.userBusy(ctx, in.ActorID); err != nil {
		return nil, err
	} else if busy {
		return nil, ErrBusy
	}

	inviteeIDs, err := resolveGroupInvitees(conv, in.ActorID, in.InviteeIDs)
	if err != nil {
		return nil, err
	}

	actor, err := s.requireUser(ctx, in.ActorID)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	callID := bson.NewObjectID()
	room := livekit.GroupRoomName(callID.Hex())
	participants := []model.CallParticipant{{
		UserID: in.ActorID, Role: model.ParticipantRoleHost, Status: model.ParticipantStatusJoined,
		HomeCountry: actor.HomeCountry, LiveKitIdentity: in.ActorID.Hex(), InvitedAt: now, JoinedAt: &now,
	}}
	userIDs := []bson.ObjectID{in.ActorID}
	countries := []string{actor.HomeCountry}
	inviteNotify := make([]bson.ObjectID, 0, len(inviteeIDs))

	for _, id := range inviteeIDs {
		u, err := s.requireUser(ctx, id)
		if err != nil {
			return nil, err
		}
		status := model.ParticipantStatusRinging
		busy, err := s.userBusy(ctx, id)
		if err != nil {
			return nil, err
		}
		if busy {
			status = model.ParticipantStatusBusy
		} else {
			inviteNotify = append(inviteNotify, id)
		}
		participants = append(participants, model.CallParticipant{
			UserID: id, Role: model.ParticipantRoleMember, Status: status,
			HomeCountry: u.HomeCountry, LiveKitIdentity: id.Hex(), InvitedAt: now,
		})
		userIDs = append(userIDs, id)
		countries = append(countries, u.HomeCountry)
	}

	countries = model.UniqueCountries(countries)
	call := &model.Call{
		ID: callID, Type: model.CallTypeGroup, MediaMode: mediaMode,
		CallScope: model.ClassifyScope(countries), Status: model.CallStatusActive,
		ConversationID: &convID, CreatedBy: in.ActorID, ParticipantUserIDs: userIDs,
		Countries: countries, Participants: participants, LiveKitRoomName: room,
		LiveKitConfigID: model.DefaultLiveKitConfigID, ClientRequestID: strings.TrimSpace(in.ClientRequestID),
		RingingExpiresAt: now.Add(s.ringTTL), AnsweredAt: &now, CreatedAt: now, UpdatedAt: now, Version: 1,
	}

	if err := s.media.CreateRoom(ctx, room); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrLiveKitUnavailable, err)
	}
	if _, err := s.calls.Insert(ctx, call); err != nil {
		_ = s.media.DeleteRoom(ctx, room)
		return nil, err
	}

	s.emit(call, appws.EventCallStarted, []bson.ObjectID{in.ActorID}, callPayload(call, actor))
	if len(inviteNotify) > 0 {
		s.emit(call, appws.EventCallIncoming, inviteNotify, incomingPayload(call, actor))
		s.pushAsync(inviteNotify, notify.PushPayload{
			Type: "incoming_call", CallID: call.ID.Hex(), MediaMode: mediaMode, CallType: model.CallTypeGroup,
			CallerID: actor.ID.Hex(), CallerName: displayOf(actor), ConversationID: convID.Hex(),
			RingingExpiresAt: call.RingingExpiresAt.Format(time.RFC3339),
		})
	}
	return s.actionWithToken(ctx, call, in.ActorID)
}

// AddParticipants invites one or more users into an active call.
//
// WhatsApp-style: inviting into an active private call keeps type=private while
// the invitee is ringing. The call becomes group only when an invitee joins
// (see JoinCall). Decline/miss of a mid-call invite does not end the private call.
// Existing group/conversation calls keep their conversation rules.
func (s *Service) AddParticipants(ctx context.Context, in AddParticipantsInput) (*CallResponse, error) {
	if len(in.UserIDs) == 0 {
		return nil, fmt.Errorf("%w: user_ids is required", ErrInvalidInput)
	}
	call, err := s.loadCall(ctx, in.CallID)
	if err != nil {
		return nil, err
	}
	if call.Status != model.CallStatusActive {
		return nil, fmt.Errorf("%w: can only add participants to an active call", ErrConflict)
	}
	actorPart, ok := call.FindParticipant(in.ActorID)
	if !ok || actorPart.Status != model.ParticipantStatusJoined {
		return nil, ErrForbidden
	}

	inviteeIDs, err := parseUniqueObjectIDs(in.UserIDs, "user_ids")
	if err != nil {
		return nil, err
	}
	for _, id := range inviteeIDs {
		if id == in.ActorID {
			return nil, fmt.Errorf("%w: cannot invite yourself", ErrSelfCall)
		}
	}

	var conv *chatmodel.Conversation
	if call.Type == model.CallTypeGroup && call.ConversationID != nil {
		if s.groups == nil {
			return nil, ErrConversationNotFound
		}
		conv, err = s.groups.FindConversationByID(ctx, *call.ConversationID)
		if err != nil {
			return nil, err
		}
		if conv == nil || !conv.IsActive() {
			return nil, ErrConversationNotFound
		}
		if !conv.IsActiveMember(in.ActorID) {
			return nil, ErrNotGroupMember
		}
	}

	actor, err := s.requireUser(ctx, in.ActorID)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	expected := call.Version
	wasPrivate := call.Type == model.CallTypePrivate

	inviteNotify := make([]bson.ObjectID, 0, len(inviteeIDs))
	invitedUsers := make([]bson.ObjectID, 0, len(inviteeIDs))
	addedAny := false

	for _, inviteeID := range inviteeIDs {
		if existing, found := call.FindParticipant(inviteeID); found {
			switch existing.Status {
			case model.ParticipantStatusJoined, model.ParticipantStatusRinging:
				continue // already on the call
			}
			// Re-invite declined/left/missed/busy participants below.
		}

		invitee, err := s.requireUser(ctx, inviteeID)
		if err != nil {
			return nil, err
		}

		if conv != nil {
			if !conv.IsActiveMember(inviteeID) {
				return nil, fmt.Errorf("%w: invitee is not an active group member", ErrNotGroupMember)
			}
		} else {
			blocked, err := s.friends.IsBlockedEitherWay(ctx, in.ActorID, inviteeID)
			if err != nil {
				return nil, err
			}
			if blocked {
				return nil, ErrNotFriends
			}
			friends, err := s.friends.AreFriends(ctx, in.ActorID, inviteeID)
			if err != nil {
				return nil, err
			}
			if !friends {
				return nil, ErrNotFriends
			}
		}

		status := model.ParticipantStatusRinging
		busy, err := s.userBusy(ctx, inviteeID)
		if err != nil {
			return nil, err
		}
		if busy {
			status = model.ParticipantStatusBusy
		} else {
			inviteNotify = append(inviteNotify, inviteeID)
		}

		if idx := indexOfParticipant(call, inviteeID); idx >= 0 {
			call.Participants[idx].Role = model.ParticipantRoleMember
			call.Participants[idx].Status = status
			call.Participants[idx].InvitedAt = now
			call.Participants[idx].JoinedAt = nil
			call.Participants[idx].LeftAt = nil
			call.Participants[idx].HomeCountry = invitee.HomeCountry
			call.Participants[idx].LiveKitIdentity = inviteeID.Hex()
		} else {
			call.Participants = append(call.Participants, model.CallParticipant{
				UserID: inviteeID, Role: model.ParticipantRoleMember, Status: status,
				HomeCountry: invitee.HomeCountry, LiveKitIdentity: inviteeID.Hex(), InvitedAt: now,
			})
			call.ParticipantUserIDs = append(call.ParticipantUserIDs, inviteeID)
		}
		call.Countries = model.UniqueCountries(append(call.Countries, invitee.HomeCountry))
		invitedUsers = append(invitedUsers, inviteeID)
		addedAny = true
	}

	if !addedAny {
		// All invitees already ringing/joined — return current call (idempotent).
		return s.toCallResponse(ctx, call), nil
	}

	// Stay private until an invitee actually joins (WhatsApp mid-call add).

	call.CallScope = model.ClassifyScope(call.Countries)
	if len(inviteNotify) > 0 || hasRingingParticipant(call) {
		call.RingingExpiresAt = now.Add(s.ringTTL)
	}

	updated, err := s.calls.ReplaceIfVersion(ctx, call, expected)
	if err != nil {
		return nil, mapRepoErr(err)
	}

	joinedIDs := joinedParticipantIDs(updated)
	s.emit(updated, appws.EventCallUpdated, participantIDs(updated), map[string]any{
		"call_id":            updated.ID.Hex(),
		"call":               s.toCallResponse(ctx, updated),
		"converted":          false,
		"pending_conference": wasPrivate && updated.Type == model.CallTypePrivate,
	})
	if len(invitedUsers) > 0 {
		s.emit(updated, appws.EventCallParticipantInvited, joinedIDs, map[string]any{
			"call_id":          updated.ID.Hex(),
			"invited_by":       in.ActorID.Hex(),
			"invitee_user_ids": objectIDsToHex(invitedUsers),
			"call":             s.toCallResponse(ctx, updated),
		})
	}
	if len(inviteNotify) > 0 {
		s.emit(updated, appws.EventCallIncoming, inviteNotify, incomingPayload(updated, actor))
		push := notify.PushPayload{
			Type: "incoming_call", CallID: updated.ID.Hex(), MediaMode: updated.MediaMode,
			CallType: updated.Type, CallerID: actor.ID.Hex(), CallerName: displayOf(actor),
			RingingExpiresAt: updated.RingingExpiresAt.Format(time.RFC3339),
		}
		if updated.ConversationID != nil {
			push.ConversationID = updated.ConversationID.Hex()
		}
		s.pushAsync(inviteNotify, push)
	}
	return s.toCallResponse(ctx, updated), nil
}

// AcceptCall accepts a private ringing call.
func (s *Service) AcceptCall(ctx context.Context, actorID bson.ObjectID, callID string) (*CallActionResponse, error) {
	call, err := s.loadCall(ctx, callID)
	if err != nil {
		return nil, err
	}
	if call.Type != model.CallTypePrivate {
		return nil, fmt.Errorf("%w: use join for group calls", ErrInvalidInput)
	}
	p, ok := call.FindParticipant(actorID)
	if !ok || p.Role != model.ParticipantRoleCallee {
		return nil, ErrForbidden
	}
	if call.Status != model.CallStatusRinging {
		return nil, ErrConflict
	}
	now := time.Now().UTC()
	expected := call.Version
	call.Status = model.CallStatusActive
	call.AnsweredAt = &now
	for i := range call.Participants {
		if call.Participants[i].UserID == actorID {
			call.Participants[i].Status = model.ParticipantStatusJoined
			call.Participants[i].JoinedAt = &now
		}
	}
	updated, err := s.calls.ReplaceIfVersion(ctx, call, expected)
	if err != nil {
		return nil, mapRepoErr(err)
	}
	s.emit(updated, appws.EventCallAccepted, participantIDs(updated), callPayload(updated, nil))
	s.emit(updated, appws.EventCallStarted, participantIDs(updated), callPayload(updated, nil))
	return s.actionWithToken(ctx, updated, actorID)
}

// JoinCall joins a group call invite, or accepts a mid-call invite on an
// active private call (which then converts to group — WhatsApp conference).
func (s *Service) JoinCall(ctx context.Context, actorID bson.ObjectID, callID string) (*CallActionResponse, error) {
	call, err := s.loadCall(ctx, callID)
	if err != nil {
		return nil, err
	}
	midPrivateInvite := call.Type == model.CallTypePrivate && call.Status == model.CallStatusActive
	if call.Type != model.CallTypeGroup && !midPrivateInvite {
		return nil, fmt.Errorf("%w: use accept for private ringing calls", ErrInvalidInput)
	}
	if call.Status != model.CallStatusRinging && call.Status != model.CallStatusActive {
		return nil, ErrConflict
	}
	p, ok := call.FindParticipant(actorID)
	if !ok {
		return nil, ErrForbidden
	}
	if p.Status != model.ParticipantStatusRinging && p.Status != model.ParticipantStatusBusy {
		if p.Status == model.ParticipantStatusJoined {
			return s.actionWithToken(ctx, call, actorID)
		}
		return nil, ErrConflict
	}
	if call.ConversationID != nil && s.groups != nil {
		conv, err := s.groups.FindConversationByID(ctx, *call.ConversationID)
		if err != nil {
			return nil, err
		}
		if conv == nil || !conv.IsActiveMember(actorID) {
			return nil, ErrNotGroupMember
		}
	}
	now := time.Now().UTC()
	expected := call.Version
	wasPrivate := call.Type == model.CallTypePrivate
	for i := range call.Participants {
		if call.Participants[i].UserID == actorID {
			call.Participants[i].Status = model.ParticipantStatusJoined
			call.Participants[i].JoinedAt = &now
		}
	}
	if call.Status == model.CallStatusRinging {
		call.Status = model.CallStatusActive
		call.AnsweredAt = &now
	}
	converted := false
	if wasPrivate {
		// First mid-call accept turns the private call into a conference.
		call.Type = model.CallTypeGroup
		converted = true
	}
	updated, err := s.calls.ReplaceIfVersion(ctx, call, expected)
	if err != nil {
		return nil, mapRepoErr(err)
	}
	payload := map[string]any{
		"call_id": updated.ID.Hex(), "user_id": actorID.Hex(), "call": s.toCallResponse(ctx, updated),
	}
	if converted {
		payload["converted"] = true
	}
	s.emit(updated, appws.EventCallParticipantJoined, otherParticipantIDs(updated, actorID), payload)
	if converted {
		s.emit(updated, appws.EventCallUpdated, participantIDs(updated), map[string]any{
			"call_id": updated.ID.Hex(), "call": s.toCallResponse(ctx, updated), "converted": true,
		})
	}
	return s.actionWithToken(ctx, updated, actorID)
}

// DeclineCall declines a ringing invite (private or group).
func (s *Service) DeclineCall(ctx context.Context, actorID bson.ObjectID, callID string) (*CallResponse, error) {
	call, err := s.loadCall(ctx, callID)
	if err != nil {
		return nil, err
	}
	p, ok := call.FindParticipant(actorID)
	if !ok {
		return nil, ErrForbidden
	}
	if p.Status != model.ParticipantStatusRinging {
		return nil, ErrConflict
	}
	now := time.Now().UTC()
	expected := call.Version
	for i := range call.Participants {
		if call.Participants[i].UserID == actorID {
			call.Participants[i].Status = model.ParticipantStatusDeclined
			call.Participants[i].LeftAt = &now
		}
	}
	// Classic private ringing decline ends the call. Mid-call invite decline on an
	// already-active private call (or any group call) only drops that invitee.
	endWhole := call.Type == model.CallTypePrivate && call.Status == model.CallStatusRinging
	if endWhole {
		call.Status = model.CallStatusEnded
		call.EndedReason = model.EndedReasonDeclined
		call.EndedAt = &now
	}
	updated, err := s.calls.ReplaceIfVersion(ctx, call, expected)
	if err != nil {
		return nil, mapRepoErr(err)
	}
	if endWhole {
		s.emit(updated, appws.EventCallDeclined, participantIDs(updated), callPayload(updated, nil))
		s.emit(updated, appws.EventCallEnded, participantIDs(updated), callPayload(updated, nil))
		s.cleanupRoom(ctx, updated)
		s.pushAsync([]bson.ObjectID{updated.CreatedBy}, notify.PushPayload{Type: "call_ended", CallID: updated.ID.Hex()})
	} else {
		s.emit(updated, appws.EventCallParticipantDeclined, otherParticipantIDs(updated, actorID), map[string]any{
			"call_id": updated.ID.Hex(),
			"user_id": actorID.Hex(),
			"call":    s.toCallResponse(ctx, updated),
		})
	}
	return s.toCallResponse(ctx, updated), nil
}

// CancelCall cancels a ringing private call, or a group call before others join.
func (s *Service) CancelCall(ctx context.Context, actorID bson.ObjectID, callID string) (*CallResponse, error) {
	call, err := s.loadCall(ctx, callID)
	if err != nil {
		return nil, err
	}
	if call.CreatedBy != actorID {
		return nil, ErrForbidden
	}
	if call.Type == model.CallTypePrivate {
		if call.Status != model.CallStatusRinging {
			return nil, ErrConflict
		}
	} else {
		// Group: only if no other joined yet.
		if call.JoinedCount() > 1 {
			return nil, fmt.Errorf("%w: use end to terminate group call with joined members", ErrConflict)
		}
		if call.Status == model.CallStatusEnded {
			return nil, ErrConflict
		}
	}
	now := time.Now().UTC()
	expected := call.Version
	call.Status = model.CallStatusEnded
	call.EndedReason = model.EndedReasonCancelled
	call.EndedAt = &now
	for i := range call.Participants {
		if call.Participants[i].Status == model.ParticipantStatusRinging {
			call.Participants[i].Status = model.ParticipantStatusMissed
			call.Participants[i].LeftAt = &now
		} else if call.Participants[i].Status == model.ParticipantStatusJoined {
			call.Participants[i].Status = model.ParticipantStatusLeft
			call.Participants[i].LeftAt = &now
		}
	}
	updated, err := s.calls.ReplaceIfVersion(ctx, call, expected)
	if err != nil {
		return nil, mapRepoErr(err)
	}
	s.emit(updated, appws.EventCallCancelled, participantIDs(updated), callPayload(updated, nil))
	s.emit(updated, appws.EventCallEnded, participantIDs(updated), callPayload(updated, nil))
	s.cleanupRoom(ctx, updated)
	s.pushAsync(participantIDs(updated), notify.PushPayload{Type: "call_cancelled", CallID: updated.ID.Hex()})
	return s.toCallResponse(ctx, updated), nil
}

// LeaveCall lets a joined group participant leave.
//
// WhatsApp-style: if more than 2 people remain joined after leave, the call
// continues. If leaving would leave 0 or 1 joined participant, the whole call
// ends for everyone (a 2-person conference cannot continue with one person).
func (s *Service) LeaveCall(ctx context.Context, actorID bson.ObjectID, callID string) (*CallResponse, error) {
	call, err := s.loadCall(ctx, callID)
	if err != nil {
		return nil, err
	}
	if call.Type != model.CallTypeGroup {
		return nil, fmt.Errorf("%w: use end for private calls", ErrInvalidInput)
	}
	p, ok := call.FindParticipant(actorID)
	if !ok || p.Status != model.ParticipantStatusJoined {
		return nil, ErrForbidden
	}
	now := time.Now().UTC()
	expected := call.Version
	for i := range call.Participants {
		if call.Participants[i].UserID == actorID {
			call.Participants[i].Status = model.ParticipantStatusLeft
			call.Participants[i].LeftAt = &now
		}
	}
	joinedLeft := 0
	for _, part := range call.Participants {
		if part.Status == model.ParticipantStatusJoined {
			joinedLeft++
		}
	}
	// Keep conference alive only while at least 2 people are still in the call.
	endAll := joinedLeft <= 1
	if endAll {
		for i := range call.Participants {
			switch call.Participants[i].Status {
			case model.ParticipantStatusJoined:
				call.Participants[i].Status = model.ParticipantStatusLeft
				call.Participants[i].LeftAt = &now
			case model.ParticipantStatusRinging:
				call.Participants[i].Status = model.ParticipantStatusMissed
				call.Participants[i].LeftAt = &now
			}
		}
		call.Status = model.CallStatusEnded
		call.EndedReason = model.EndedReasonCompleted
		call.EndedAt = &now
		setDuration(call)
	}
	updated, err := s.calls.ReplaceIfVersion(ctx, call, expected)
	if err != nil {
		return nil, mapRepoErr(err)
	}
	if s.media != nil {
		_ = s.media.RemoveParticipant(ctx, updated.LiveKitRoomName, actorID.Hex())
	}
	s.emit(updated, appws.EventCallParticipantLeft, otherParticipantIDs(updated, actorID), map[string]any{
		"call_id": updated.ID.Hex(),
		"user_id": actorID.Hex(),
		"call":    s.toCallResponse(ctx, updated),
	})
	if endAll {
		s.emit(updated, appws.EventCallEnded, participantIDs(updated), callPayload(updated, nil))
		s.cleanupRoom(ctx, updated)
		s.pushAsync(participantIDs(updated), notify.PushPayload{Type: "call_ended", CallID: updated.ID.Hex()})
	}
	return s.toCallResponse(ctx, updated), nil
}

// EndCall ends a private call (either party) or group call (starter/admin).
func (s *Service) EndCall(ctx context.Context, actorID bson.ObjectID, callID string) (*CallResponse, error) {
	call, err := s.loadCall(ctx, callID)
	if err != nil {
		return nil, err
	}
	if call.Status == model.CallStatusEnded {
		return nil, ErrConflict
	}
	if call.Status == model.CallStatusRinging {
		return nil, fmt.Errorf("%w: use cancel or decline while ringing", ErrConflict)
	}
	if call.Status != model.CallStatusActive {
		return nil, ErrConflict
	}
	if !call.IsParticipant(actorID) {
		return nil, ErrForbidden
	}
	if call.Type == model.CallTypeGroup {
		if call.CreatedBy != actorID {
			if call.ConversationID == nil || s.groups == nil {
				return nil, ErrForbidden
			}
			conv, err := s.groups.FindConversationByID(ctx, *call.ConversationID)
			if err != nil {
				return nil, err
			}
			if conv == nil || !conv.IsAdmin(actorID) {
				return nil, ErrForbidden
			}
		}
	}
	now := time.Now().UTC()
	expected := call.Version
	call.Status = model.CallStatusEnded
	call.EndedReason = model.EndedReasonCompleted
	call.EndedAt = &now
	setDuration(call)
	for i := range call.Participants {
		if call.Participants[i].Status == model.ParticipantStatusJoined {
			call.Participants[i].Status = model.ParticipantStatusLeft
			call.Participants[i].LeftAt = &now
		} else if call.Participants[i].Status == model.ParticipantStatusRinging {
			call.Participants[i].Status = model.ParticipantStatusMissed
			call.Participants[i].LeftAt = &now
		}
	}
	updated, err := s.calls.ReplaceIfVersion(ctx, call, expected)
	if err != nil {
		return nil, mapRepoErr(err)
	}
	s.emit(updated, appws.EventCallEnded, participantIDs(updated), callPayload(updated, nil))
	s.cleanupRoom(ctx, updated)
	s.pushAsync(participantIDs(updated), notify.PushPayload{Type: "call_ended", CallID: updated.ID.Hex()})
	return s.toCallResponse(ctx, updated), nil
}

// RefreshToken remints a LiveKit token for a joined participant on a live call.
func (s *Service) RefreshToken(ctx context.Context, actorID bson.ObjectID, callID string) (*CallActionResponse, error) {
	call, err := s.loadCall(ctx, callID)
	if err != nil {
		return nil, err
	}
	if call.Status != model.CallStatusRinging && call.Status != model.CallStatusActive {
		return nil, ErrConflict
	}
	p, ok := call.FindParticipant(actorID)
	if !ok || p.Status != model.ParticipantStatusJoined {
		return nil, ErrForbidden
	}
	resp, err := s.actionWithToken(ctx, call, actorID)
	if err != nil {
		return nil, err
	}
	s.emit(call, appws.EventCallParticipantReconnected, otherParticipantIDs(call, actorID), map[string]any{
		"call_id": call.ID.Hex(), "user_id": actorID.Hex(),
	})
	return resp, nil
}

// SetMediaMode switches voice/video for an active call.
func (s *Service) SetMediaMode(ctx context.Context, actorID bson.ObjectID, callID, mediaMode string) (*CallActionResponse, error) {
	mode, err := normalizeMediaMode(mediaMode)
	if err != nil {
		return nil, err
	}
	call, err := s.loadCall(ctx, callID)
	if err != nil {
		return nil, err
	}
	if call.Status != model.CallStatusActive && call.Status != model.CallStatusRinging {
		return nil, ErrConflict
	}
	p, ok := call.FindParticipant(actorID)
	if !ok || p.Status != model.ParticipantStatusJoined {
		return nil, ErrForbidden
	}
	// Once video, cameras may turn off for voice-like UI but media_mode stays video.
	if call.MediaMode == model.MediaModeVideo && mode == model.MediaModeVoice {
		return s.actionWithToken(ctx, call, actorID)
	}
	if call.MediaMode == mode {
		return s.actionWithToken(ctx, call, actorID)
	}
	expected := call.Version
	call.MediaMode = mode
	updated, err := s.calls.ReplaceIfVersion(ctx, call, expected)
	if err != nil {
		return nil, mapRepoErr(err)
	}
	// Peers must remint LiveKit tokens after voice→video so they can publish camera.
	s.emit(updated, appws.EventCallMediaModeChanged, participantIDs(updated), map[string]any{
		"call_id":       updated.ID.Hex(),
		"media_mode":    mode,
		"user_id":       actorID.Hex(),
		"refresh_token": true,
	})
	return s.actionWithToken(ctx, updated, actorID)
}

// Signal relays mute/camera UI state over WebSocket.
func (s *Service) Signal(ctx context.Context, in SignalInput) error {
	call, err := s.loadCall(ctx, in.CallID)
	if err != nil {
		return err
	}
	p, ok := call.FindParticipant(in.ActorID)
	if !ok || p.Status != model.ParticipantStatusJoined {
		return ErrForbidden
	}
	if in.Muted != nil {
		s.emit(call, appws.EventCallMuteChanged, otherParticipantIDs(call, in.ActorID), map[string]any{
			"call_id": call.ID.Hex(), "user_id": in.ActorID.Hex(), "muted": *in.Muted,
		})
	}
	if in.Camera != nil {
		s.emit(call, appws.EventCallCameraChanged, otherParticipantIDs(call, in.ActorID), map[string]any{
			"call_id": call.ID.Hex(), "user_id": in.ActorID.Hex(), "camera_on": *in.Camera,
		})
	}
	return nil
}

// GetCall returns call detail for a participant.
func (s *Service) GetCall(ctx context.Context, actorID bson.ObjectID, callID string) (*CallResponse, error) {
	call, err := s.loadCall(ctx, callID)
	if err != nil {
		return nil, err
	}
	if !call.IsParticipant(actorID) {
		return nil, ErrForbidden
	}
	return s.toCallResponse(ctx, call), nil
}

// GetActiveCall returns the user's current ringing/active call if any.
// When the user is already joined, a LiveKit token is included so clients can
// restore media after WebSocket reconnect without a separate token round-trip.
func (s *Service) GetActiveCall(ctx context.Context, actorID bson.ObjectID) (*CallActionResponse, error) {
	call, err := s.calls.FindActiveForUser(ctx, actorID)
	if err != nil {
		return nil, err
	}
	if call == nil {
		return nil, nil
	}
	p, ok := call.FindParticipant(actorID)
	if ok && p.Status == model.ParticipantStatusJoined && s.media != nil {
		return s.actionWithToken(ctx, call, actorID)
	}
	return &CallActionResponse{Call: s.toCallResponse(ctx, call)}, nil
}

// ListHistory returns paginated history.
func (s *Service) ListHistory(ctx context.Context, actorID bson.ObjectID, filter, limitRaw, offsetRaw string) (*HistoryResponse, error) {
	limit, offset, err := parsePagination(limitRaw, offsetRaw)
	if err != nil {
		return nil, err
	}
	items, total, err := s.calls.ListHistory(ctx, actorID, filter, limit, offset)
	if err != nil {
		if strings.Contains(err.Error(), "unsupported history filter") {
			return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
		return nil, err
	}
	out := make([]CallResponse, 0, len(items))
	for i := range items {
		out = append(out, *s.toCallResponse(ctx, &items[i]))
	}
	return &HistoryResponse{Items: out, Limit: limit, Offset: offset, Total: total}, nil
}

// SweepMissedCalls marks expired ringing invites as missed.
func (s *Service) SweepMissedCalls(ctx context.Context) (int, error) {
	items, err := s.calls.ListExpiredRinging(ctx, time.Now().UTC(), 50)
	if err != nil {
		return 0, err
	}
	n := 0
	for i := range items {
		call := items[i]
		expected := call.Version
		now := time.Now().UTC()
		hadRinging := false
		for j := range call.Participants {
			if call.Participants[j].Status == model.ParticipantStatusRinging {
				hadRinging = true
				call.Participants[j].Status = model.ParticipantStatusMissed
				call.Participants[j].LeftAt = &now
			}
		}
		if !hadRinging {
			continue
		}
		endedWhole := false
		if call.Type == model.CallTypePrivate && call.Status == model.CallStatusRinging {
			// Classic unanswered private ring — end the whole call.
			call.Status = model.CallStatusEnded
			call.EndedReason = model.EndedReasonMissed
			call.EndedAt = &now
			for j := range call.Participants {
				if call.Participants[j].Status == model.ParticipantStatusJoined {
					call.Participants[j].Status = model.ParticipantStatusLeft
					call.Participants[j].LeftAt = &now
				}
			}
			endedWhole = true
		} else if call.Type == model.CallTypePrivate && call.Status == model.CallStatusActive {
			// Mid-call invite timed out — keep the original private call alive.
			endedWhole = false
		} else if call.JoinedCount() == 0 {
			call.Status = model.CallStatusEnded
			call.EndedReason = model.EndedReasonMissed
			call.EndedAt = &now
			endedWhole = true
		}
		// Bump ringing_expires_at so active group calls are not re-selected forever
		// after invitees were marked missed while the host remains joined.
		call.RingingExpiresAt = now.Add(24 * time.Hour)
		updated, err := s.calls.ReplaceIfVersion(ctx, &call, expected)
		if err != nil {
			continue
		}
		n++
		missedUsers := make([]bson.ObjectID, 0)
		for _, p := range updated.Participants {
			if p.Status == model.ParticipantStatusMissed {
				missedUsers = append(missedUsers, p.UserID)
			}
		}
		s.emit(updated, appws.EventCallMissed, append(missedUsers, updated.CreatedBy), callPayload(updated, nil))
		s.pushAsync(append(missedUsers, updated.CreatedBy), notify.PushPayload{Type: "call_missed", CallID: updated.ID.Hex()})
		if endedWhole {
			s.emit(updated, appws.EventCallEnded, participantIDs(updated), callPayload(updated, nil))
			s.cleanupRoom(ctx, updated)
		}
	}
	return n, nil
}

// HandleWebhook processes a verified LiveKit webhook.
func (s *Service) HandleWebhook(ctx context.Context, r *http.Request) error {
	if s.media == nil {
		return ErrLiveKitUnavailable
	}
	event, err := s.media.ReceiveWebhook(r)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrForbidden, err)
	}
	eventID := event.GetId()
	ok, err := s.calls.TryRecordWebhookEvent(ctx, eventID)
	if err != nil {
		return err
	}
	if !ok {
		return nil // duplicate
	}
	roomName := ""
	if event.Room != nil {
		roomName = event.Room.GetName()
	}
	if roomName == "" {
		return nil
	}
	call, err := s.calls.FindByRoomName(ctx, roomName)
	if err != nil || call == nil || call.Status == model.CallStatusEnded {
		return err
	}
	switch event.GetEvent() {
	case "participant_left", "participant_disconnected":
		// Notify peers only. Do not flip Mongo joined→left here so clients can
		// remint tokens and rejoin within LiveKit's room empty/departure timeouts.
		// Authoritative hang-up is room_finished (or explicit HTTP leave/end).
		identity := ""
		if event.Participant != nil {
			identity = event.Participant.GetIdentity()
		}
		userID, err := bson.ObjectIDFromHex(identity)
		if err != nil {
			return nil
		}
		s.emit(call, appws.EventCallParticipantDisconnected, otherParticipantIDs(call, userID), map[string]any{
			"call_id": call.ID.Hex(), "user_id": identity,
		})
	case "room_finished":
		if call.Status == model.CallStatusEnded {
			return nil
		}
		now := time.Now().UTC()
		expected := call.Version
		call.Status = model.CallStatusEnded
		if call.EndedReason == "" {
			call.EndedReason = model.EndedReasonDisconnected
		}
		call.EndedAt = &now
		setDuration(call)
		for i := range call.Participants {
			if call.Participants[i].Status == model.ParticipantStatusJoined {
				call.Participants[i].Status = model.ParticipantStatusLeft
				call.Participants[i].LeftAt = &now
			}
		}
		updated, err := s.calls.ReplaceIfVersion(ctx, call, expected)
		if err != nil {
			return mapRepoErr(err)
		}
		s.emit(updated, appws.EventCallEnded, participantIDs(updated), callPayload(updated, nil))
	}
	return nil
}

func (s *Service) idempotentStart(ctx context.Context, creator bson.ObjectID, clientRequestID string) (*model.Call, error) {
	clientRequestID = strings.TrimSpace(clientRequestID)
	if clientRequestID == "" {
		return nil, nil
	}
	return s.calls.FindByClientRequest(ctx, creator, clientRequestID)
}

func (s *Service) userBusy(ctx context.Context, userID bson.ObjectID) (bool, error) {
	call, err := s.calls.FindActiveForUser(ctx, userID)
	if err != nil {
		return false, err
	}
	return call != nil, nil
}

func (s *Service) requireUser(ctx context.Context, id bson.ObjectID) (*authmodel.User, error) {
	u, err := s.users.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, ErrUserNotFound
	}
	return u, nil
}

func (s *Service) loadCall(ctx context.Context, callID string) (*model.Call, error) {
	oid, err := parseObjectID(callID, "call_id")
	if err != nil {
		return nil, err
	}
	call, err := s.calls.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	if call == nil {
		return nil, ErrCallNotFound
	}
	return call, nil
}

func (s *Service) actionWithToken(ctx context.Context, call *model.Call, actorID bson.ObjectID) (*CallActionResponse, error) {
	if s.media == nil {
		return nil, ErrLiveKitUnavailable
	}

	// Mint the LiveKit JWT in parallel with call profile enrichment so accept/join
	// HTTP latency is dominated by the slower of the two, not their sum.
	type mintResult struct {
		token string
		err   error
	}
	mintCh := make(chan mintResult, 1)
	go func() {
		name := actorID.Hex()
		if s.users != nil {
			if user, err := s.users.FindByID(ctx, actorID); err == nil && user != nil {
				name = displayOf(user)
			}
		}
		token, err := s.media.MintToken(livekit.TokenParams{
			Identity:   actorID.Hex(),
			Name:       name,
			RoomName:   call.LiveKitRoomName,
			CanPublish: true,
			CanVideo:   call.MediaMode == model.MediaModeVideo,
			TTL:        s.tokenTTL,
		})
		mintCh <- mintResult{token: token, err: err}
	}()

	callResp := s.toCallResponse(ctx, call)
	minted := <-mintCh
	if minted.err != nil {
		return nil, fmt.Errorf("%w: %v", ErrLiveKitUnavailable, minted.err)
	}
	return &CallActionResponse{
		Call: callResp,
		LiveKit: &LiveKitInfo{
			URL:      s.media.URL(),
			Token:    minted.token,
			RoomName: call.LiveKitRoomName,
		},
	}, nil
}

func (s *Service) cleanupRoom(ctx context.Context, call *model.Call) {
	if s.media == nil || call == nil {
		return
	}
	_ = s.media.DeleteRoom(ctx, call.LiveKitRoomName)
}

func (s *Service) emit(call *model.Call, eventType string, userIDs []bson.ObjectID, data any) {
	if s.ws == nil || len(userIDs) == 0 {
		return
	}
	s.ws.NotifyUsers(userIDs, eventType, data)
}

// pushAsync delivers FCM off the call critical path so token/WS responses are
// never blocked by Firebase or device-token Mongo lookups (often 100ms–seconds).
func (s *Service) pushAsync(userIDs []bson.ObjectID, payload notify.PushPayload) {
	if s == nil || s.push == nil || len(userIDs) == 0 {
		return
	}
	ids := append([]bson.ObjectID(nil), userIDs...)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_ = s.push.SendToUsers(ctx, ids, payload)
	}()
}

func (s *Service) toCallResponse(ctx context.Context, call *model.Call) *CallResponse {
	if call == nil {
		return nil
	}
	profiles := map[string]*authmodel.User{}
	ids := make([]bson.ObjectID, 0, len(call.Participants))
	for _, p := range call.Participants {
		ids = append(ids, p.UserID)
	}
	if s.users != nil {
		users, err := s.users.FindByIDs(ctx, ids)
		if err == nil {
			for _, u := range users {
				profiles[u.ID.Hex()] = u
			}
		}
	}
	parts := make([]ParticipantResponse, 0, len(call.Participants))
	for _, p := range call.Participants {
		pr := ParticipantResponse{
			UserID: p.UserID.Hex(), Role: p.Role, Status: p.Status, HomeCountry: p.HomeCountry,
			LiveKitIdentity: p.LiveKitIdentity, InvitedAt: p.InvitedAt, JoinedAt: p.JoinedAt, LeftAt: p.LeftAt,
		}
		if u := profiles[p.UserID.Hex()]; u != nil {
			pr.Username = optStr(u.Username)
			pr.DisplayName = optStr(u.DisplayName)
			pr.ProfileImage = optStr(u.ProfileImage)
		}
		parts = append(parts, pr)
	}
	resp := &CallResponse{
		ID: call.ID.Hex(), Type: call.Type, MediaMode: call.MediaMode, CallScope: call.CallScope,
		Status: call.Status, EndedReason: call.EndedReason, CreatedBy: call.CreatedBy.Hex(),
		Participants: parts, Countries: call.Countries, LiveKitRoomName: call.LiveKitRoomName,
		AnsweredAt: call.AnsweredAt, EndedAt: call.EndedAt, DurationSeconds: call.DurationSeconds,
		CreatedAt: call.CreatedAt, UpdatedAt: call.UpdatedAt,
	}
	if !call.RingingExpiresAt.IsZero() && (call.Status == model.CallStatusRinging || hasRingingParticipant(call)) {
		exp := call.RingingExpiresAt
		resp.RingingExpiresAt = &exp
	}
	if call.ConversationID != nil {
		s := call.ConversationID.Hex()
		resp.ConversationID = &s
	}
	return resp
}

func setDuration(call *model.Call) {
	if call.AnsweredAt == nil || call.EndedAt == nil {
		return
	}
	secs := int(call.EndedAt.Sub(*call.AnsweredAt).Seconds())
	if secs < 0 {
		secs = 0
	}
	call.DurationSeconds = &secs
}

func resolveGroupInvitees(conv *chatmodel.Conversation, actor bson.ObjectID, raw []string) ([]bson.ObjectID, error) {
	active := conv.ActiveMemberIDs()
	activeSet := map[string]bson.ObjectID{}
	for _, id := range active {
		if id != actor {
			activeSet[id.Hex()] = id
		}
	}
	if len(raw) == 0 {
		out := make([]bson.ObjectID, 0, len(activeSet))
		for _, id := range activeSet {
			out = append(out, id)
		}
		return out, nil
	}
	out := make([]bson.ObjectID, 0, len(raw))
	seen := map[string]struct{}{}
	for _, r := range raw {
		id, err := parseObjectID(r, "invitee_ids")
		if err != nil {
			return nil, err
		}
		if id == actor {
			return nil, fmt.Errorf("%w: invitee_ids must not include the starter", ErrInvalidInput)
		}
		if _, ok := activeSet[id.Hex()]; !ok {
			return nil, fmt.Errorf("%w: invitee is not an active group member", ErrNotGroupMember)
		}
		if _, ok := seen[id.Hex()]; ok {
			continue
		}
		seen[id.Hex()] = struct{}{}
		out = append(out, id)
	}
	return out, nil
}

func normalizeMediaMode(raw string) (string, error) {
	switch strings.TrimSpace(strings.ToLower(raw)) {
	case model.MediaModeVoice:
		return model.MediaModeVoice, nil
	case model.MediaModeVideo:
		return model.MediaModeVideo, nil
	case "":
		return "", fmt.Errorf("%w: media_mode is required", ErrInvalidInput)
	default:
		return "", fmt.Errorf("%w: media_mode must be voice or video", ErrInvalidInput)
	}
}

func parseObjectID(raw, field string) (bson.ObjectID, error) {
	if strings.TrimSpace(raw) == "" {
		return bson.ObjectID{}, fmt.Errorf("%w: %s is required", ErrInvalidInput, field)
	}
	oid, err := bson.ObjectIDFromHex(raw)
	if err != nil {
		return bson.ObjectID{}, fmt.Errorf("%w: %s must be a valid ObjectID", ErrInvalidInput, field)
	}
	return oid, nil
}

func parseUniqueObjectIDs(raw []string, field string) ([]bson.ObjectID, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: %s is required", ErrInvalidInput, field)
	}
	out := make([]bson.ObjectID, 0, len(raw))
	seen := map[string]struct{}{}
	for _, r := range raw {
		id, err := parseObjectID(r, field)
		if err != nil {
			return nil, err
		}
		if _, ok := seen[id.Hex()]; ok {
			continue
		}
		seen[id.Hex()] = struct{}{}
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: %s is required", ErrInvalidInput, field)
	}
	return out, nil
}

func indexOfParticipant(call *model.Call, userID bson.ObjectID) int {
	if call == nil {
		return -1
	}
	for i, p := range call.Participants {
		if p.UserID == userID {
			return i
		}
	}
	return -1
}

func joinedParticipantIDs(call *model.Call) []bson.ObjectID {
	if call == nil {
		return nil
	}
	out := make([]bson.ObjectID, 0, len(call.Participants))
	for _, p := range call.Participants {
		if p.Status == model.ParticipantStatusJoined {
			out = append(out, p.UserID)
		}
	}
	return out
}

func objectIDsToHex(ids []bson.ObjectID) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, id.Hex())
	}
	return out
}

func parsePagination(limitRaw, offsetRaw string) (int64, int64, error) {
	limit := defaultHistoryLimit
	if limitRaw != "" {
		parsed, err := strconv.ParseInt(limitRaw, 10, 64)
		if err != nil || parsed < 1 {
			return 0, 0, fmt.Errorf("%w: limit must be a positive integer", ErrInvalidInput)
		}
		if parsed > maxHistoryLimit {
			parsed = maxHistoryLimit
		}
		limit = parsed
	}
	offset := int64(0)
	if offsetRaw != "" {
		parsed, err := strconv.ParseInt(offsetRaw, 10, 64)
		if err != nil || parsed < 0 {
			return 0, 0, fmt.Errorf("%w: offset must be a non-negative integer", ErrInvalidInput)
		}
		offset = parsed
	}
	return limit, offset, nil
}

func mapRepoErr(err error) error {
	switch {
	case errors.Is(err, liverepo.ErrConflict):
		return ErrConflict
	case errors.Is(err, liverepo.ErrCallNotFound):
		return ErrCallNotFound
	default:
		return err
	}
}

func hasRingingParticipant(call *model.Call) bool {
	if call == nil {
		return false
	}
	for _, p := range call.Participants {
		if p.Status == model.ParticipantStatusRinging {
			return true
		}
	}
	return false
}

func participantIDs(call *model.Call) []bson.ObjectID {
	if call == nil {
		return nil
	}
	out := make([]bson.ObjectID, 0, len(call.Participants))
	for _, p := range call.Participants {
		out = append(out, p.UserID)
	}
	return out
}

func otherParticipantIDs(call *model.Call, exclude bson.ObjectID) []bson.ObjectID {
	out := make([]bson.ObjectID, 0, len(call.Participants))
	for _, p := range call.Participants {
		if p.UserID != exclude {
			out = append(out, p.UserID)
		}
	}
	return out
}

func optStr(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func displayOf(u *authmodel.User) string {
	if u == nil {
		return ""
	}
	if u.DisplayName != "" {
		return u.DisplayName
	}
	if u.Username != "" {
		return u.Username
	}
	return u.ID.Hex()
}

func callPayload(call *model.Call, _ *authmodel.User) map[string]any {
	return map[string]any{"call_id": call.ID.Hex(), "status": call.Status, "type": call.Type, "media_mode": call.MediaMode}
}

func incomingPayload(call *model.Call, caller *authmodel.User) map[string]any {
	payload := map[string]any{
		"call_id":            call.ID.Hex(),
		"type":               call.Type,
		"status":             call.Status,
		"media_mode":         call.MediaMode,
		"call_scope":         call.CallScope,
		"ringing_expires_at": call.RingingExpiresAt.UTC().Format(time.RFC3339),
		// Clients should Join (not Accept) for mid-call invites on an active private call.
		"mid_call_invite": call.Type == model.CallTypePrivate && call.Status == model.CallStatusActive,
		"caller": map[string]any{
			"user_id":       caller.ID.Hex(),
			"username":      optStr(caller.Username),
			"display_name":  optStr(caller.DisplayName),
			"profile_image": optStr(caller.ProfileImage),
		},
	}
	if call.ConversationID != nil {
		payload["conversation_id"] = call.ConversationID.Hex()
	}
	return payload
}
