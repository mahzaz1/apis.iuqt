package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	authmodel "apis.iuqt/internal/modules/auth/model"
	authrepo "apis.iuqt/internal/modules/auth/repository"
	"apis.iuqt/internal/modules/friends/model"
	friendsrepo "apis.iuqt/internal/modules/friends/repository"

	"go.mongodb.org/mongo-driver/v2/bson"
)

const (
	defaultFriendsLimit = int64(20)
	maxFriendsLimit     = int64(100)
)

var (
	// ErrInvalidInput is returned for malformed request fields.
	ErrInvalidInput = errors.New("invalid input")
	// ErrUserNotFound is returned when the target user does not exist.
	ErrUserNotFound = errors.New("user not found")
	// ErrSelfRequest is returned when a user tries to friend themselves.
	ErrSelfRequest = errors.New("cannot send friend request to yourself")
	// ErrAlreadyFriends is returned when the users are already friends.
	ErrAlreadyFriends = errors.New("already friends")
	// ErrRequestAlreadyPending is returned when the sender already has a pending request to the receiver.
	ErrRequestAlreadyPending = errors.New("friend request already pending")
	// ErrIncomingRequestPending is returned when the receiver already sent a pending request to the sender.
	ErrIncomingRequestPending = errors.New("incoming friend request already pending")
	// ErrRequestNotFound is returned when a friend request cannot be found.
	ErrRequestNotFound = errors.New("friend request not found")
	// ErrFriendshipNotFound is returned when no friendship exists.
	ErrFriendshipNotFound = errors.New("friendship not found")
	// ErrNotPending is returned when the request is not pending.
	ErrNotPending = errors.New("friend request is not pending")
	// ErrForbidden is returned when the caller cannot perform the action.
	ErrForbidden = errors.New("forbidden")
)

// IncomingRequestError carries the existing reverse pending request ID.
type IncomingRequestError struct {
	RequestID string
}

func (e *IncomingRequestError) Error() string {
	return ErrIncomingRequestPending.Error()
}

func (e *IncomingRequestError) Unwrap() error {
	return ErrIncomingRequestPending
}

// Service holds friendship business logic.
type Service struct {
	friends *friendsrepo.Repository
	users   *authrepo.Repository
}

// New creates a friends service.
func New(friends *friendsrepo.Repository, users *authrepo.Repository) *Service {
	return &Service{friends: friends, users: users}
}

// FriendRequestResponse is the API representation of a friend request.
type FriendRequestResponse struct {
	ID         string    `json:"id"`
	SenderID   string    `json:"sender_id"`
	ReceiverID string    `json:"receiver_id"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// IncomingRequestItem is a pending request received by the authenticated user.
type IncomingRequestItem struct {
	ID           string    `json:"id"`
	SenderID     string    `json:"sender_id"`
	Username     *string   `json:"username"`
	DisplayName  *string   `json:"display_name"`
	ProfileImage *string   `json:"profile_image"`
	CreatedAt    time.Time `json:"created_at"`
}

// OutgoingRequestItem is a pending request sent by the authenticated user.
type OutgoingRequestItem struct {
	ID           string    `json:"id"`
	ReceiverID   string    `json:"receiver_id"`
	Username     *string   `json:"username"`
	DisplayName  *string   `json:"display_name"`
	ProfileImage *string   `json:"profile_image"`
	CreatedAt    time.Time `json:"created_at"`
}

// FriendItem is an accepted friend in the friends list.
type FriendItem struct {
	ID           string    `json:"id"`
	Username     *string   `json:"username"`
	DisplayName  *string   `json:"display_name"`
	ProfileImage *string   `json:"profile_image"`
	FriendsSince time.Time `json:"friends_since"`
}

// FriendsListResponse is a paginated friends list.
type FriendsListResponse struct {
	Items  []FriendItem `json:"items"`
	Limit  int64        `json:"limit"`
	Offset int64        `json:"offset"`
	Total  int64        `json:"total"`
}

// FriendshipStatusResponse describes the relationship with another user.
type FriendshipStatusResponse struct {
	UserID    string  `json:"user_id"`
	Status    string  `json:"status"`
	RequestID *string `json:"request_id,omitempty"`
}

// SendRequestInput is the authenticated send-friend-request command.
type SendRequestInput struct {
	SenderID   bson.ObjectID
	ReceiverID string
}

// SendRequest creates a pending friend request from the authenticated sender to the receiver.
func (s *Service) SendRequest(ctx context.Context, in SendRequestInput) (*FriendRequestResponse, error) {
	if in.ReceiverID == "" {
		return nil, fmt.Errorf("%w: receiver_id is required", ErrInvalidInput)
	}

	receiverID, err := bson.ObjectIDFromHex(in.ReceiverID)
	if err != nil {
		return nil, fmt.Errorf("%w: receiver_id must be a valid ObjectID", ErrInvalidInput)
	}

	if receiverID == in.SenderID {
		return nil, ErrSelfRequest
	}

	receiver, err := s.users.FindByID(ctx, receiverID)
	if err != nil {
		return nil, err
	}
	if receiver == nil {
		return nil, ErrUserNotFound
	}

	friends, err := s.friends.AreFriends(ctx, in.SenderID, receiverID)
	if err != nil {
		return nil, err
	}
	if friends {
		return nil, ErrAlreadyFriends
	}

	outgoing, err := s.friends.FindPending(ctx, in.SenderID, receiverID)
	if err != nil {
		return nil, err
	}
	if outgoing != nil {
		return nil, ErrRequestAlreadyPending
	}

	incoming, err := s.friends.FindPending(ctx, receiverID, in.SenderID)
	if err != nil {
		return nil, err
	}
	if incoming != nil {
		return nil, &IncomingRequestError{RequestID: incoming.ID.Hex()}
	}

	created, err := s.friends.CreatePending(ctx, in.SenderID, receiverID)
	if err != nil {
		if errors.Is(err, friendsrepo.ErrDuplicatePending) {
			return nil, ErrRequestAlreadyPending
		}
		return nil, err
	}

	return toFriendRequestResponse(created), nil
}

// ListReceivedRequests returns pending requests where the user is the receiver.
func (s *Service) ListReceivedRequests(ctx context.Context, userID bson.ObjectID) ([]IncomingRequestItem, error) {
	requests, err := s.friends.ListPendingByReceiver(ctx, userID)
	if err != nil {
		return nil, err
	}

	senderIDs := make([]bson.ObjectID, 0, len(requests))
	for _, req := range requests {
		senderIDs = append(senderIDs, req.SenderID)
	}
	usersByID, err := s.usersByID(ctx, senderIDs)
	if err != nil {
		return nil, err
	}

	items := make([]IncomingRequestItem, 0, len(requests))
	for _, req := range requests {
		item := IncomingRequestItem{
			ID:        req.ID.Hex(),
			SenderID:  req.SenderID.Hex(),
			CreatedAt: req.CreatedAt,
		}
		if user := usersByID[req.SenderID.Hex()]; user != nil {
			item.Username = optionalString(user.Username)
			item.DisplayName = optionalString(user.DisplayName)
			item.ProfileImage = optionalString(user.ProfileImage)
		}
		items = append(items, item)
	}
	return items, nil
}

// ListSentRequests returns pending requests where the user is the sender.
func (s *Service) ListSentRequests(ctx context.Context, userID bson.ObjectID) ([]OutgoingRequestItem, error) {
	requests, err := s.friends.ListPendingBySender(ctx, userID)
	if err != nil {
		return nil, err
	}

	receiverIDs := make([]bson.ObjectID, 0, len(requests))
	for _, req := range requests {
		receiverIDs = append(receiverIDs, req.ReceiverID)
	}
	usersByID, err := s.usersByID(ctx, receiverIDs)
	if err != nil {
		return nil, err
	}

	items := make([]OutgoingRequestItem, 0, len(requests))
	for _, req := range requests {
		item := OutgoingRequestItem{
			ID:         req.ID.Hex(),
			ReceiverID: req.ReceiverID.Hex(),
			CreatedAt:  req.CreatedAt,
		}
		if user := usersByID[req.ReceiverID.Hex()]; user != nil {
			item.Username = optionalString(user.Username)
			item.DisplayName = optionalString(user.DisplayName)
			item.ProfileImage = optionalString(user.ProfileImage)
		}
		items = append(items, item)
	}
	return items, nil
}

// AcceptRequest accepts a pending request as the receiver and creates the friendship.
func (s *Service) AcceptRequest(ctx context.Context, actorID bson.ObjectID, requestID string) (*FriendRequestResponse, error) {
	oid, err := parseObjectID(requestID, "request_id")
	if err != nil {
		return nil, err
	}

	accepted, _, err := s.friends.AcceptRequest(ctx, oid, actorID)
	if err != nil {
		return nil, mapRepoError(err)
	}
	return toFriendRequestResponse(accepted), nil
}

// RejectRequest rejects a pending request as the receiver.
func (s *Service) RejectRequest(ctx context.Context, actorID bson.ObjectID, requestID string) (*FriendRequestResponse, error) {
	oid, err := parseObjectID(requestID, "request_id")
	if err != nil {
		return nil, err
	}

	rejected, err := s.friends.RejectRequest(ctx, oid, actorID)
	if err != nil {
		return nil, mapRepoError(err)
	}
	return toFriendRequestResponse(rejected), nil
}

// CancelRequest cancels a pending outgoing request as the sender.
func (s *Service) CancelRequest(ctx context.Context, actorID bson.ObjectID, requestID string) (*FriendRequestResponse, error) {
	oid, err := parseObjectID(requestID, "request_id")
	if err != nil {
		return nil, err
	}

	cancelled, err := s.friends.CancelRequest(ctx, oid, actorID)
	if err != nil {
		return nil, mapRepoError(err)
	}
	return toFriendRequestResponse(cancelled), nil
}

// ListFriends returns accepted friends for the authenticated user with pagination.
func (s *Service) ListFriends(ctx context.Context, userID bson.ObjectID, limitRaw, offsetRaw string) (*FriendsListResponse, error) {
	limit, offset, err := parsePagination(limitRaw, offsetRaw)
	if err != nil {
		return nil, err
	}

	friendships, total, err := s.friends.ListFriendships(ctx, userID, limit, offset)
	if err != nil {
		return nil, err
	}

	friendIDs := make([]bson.ObjectID, 0, len(friendships))
	for _, fs := range friendships {
		friendIDs = append(friendIDs, otherUserID(fs, userID))
	}
	usersByID, err := s.usersByID(ctx, friendIDs)
	if err != nil {
		return nil, err
	}

	items := make([]FriendItem, 0, len(friendships))
	for _, fs := range friendships {
		friendID := otherUserID(fs, userID)
		item := FriendItem{
			ID:           friendID.Hex(),
			FriendsSince: fs.CreatedAt,
		}
		if user := usersByID[friendID.Hex()]; user != nil {
			item.Username = optionalString(user.Username)
			item.DisplayName = optionalString(user.DisplayName)
			item.ProfileImage = optionalString(user.ProfileImage)
		}
		items = append(items, item)
	}

	return &FriendsListResponse{
		Items:  items,
		Limit:  limit,
		Offset: offset,
		Total:  total,
	}, nil
}

// RemoveFriend removes an existing friendship for either participant.
func (s *Service) RemoveFriend(ctx context.Context, actorID bson.ObjectID, otherUserIDRaw string) error {
	otherID, err := parseObjectID(otherUserIDRaw, "user_id")
	if err != nil {
		return err
	}
	if otherID == actorID {
		return fmt.Errorf("%w: cannot remove yourself", ErrInvalidInput)
	}

	if err := s.friends.RemoveFriendship(ctx, actorID, otherID); err != nil {
		return mapRepoError(err)
	}
	return nil
}

// FriendshipStatus returns the relationship between the authenticated user and another user.
func (s *Service) FriendshipStatus(ctx context.Context, actorID bson.ObjectID, otherUserIDRaw string) (*FriendshipStatusResponse, error) {
	otherID, err := parseObjectID(otherUserIDRaw, "user_id")
	if err != nil {
		return nil, err
	}
	if otherID == actorID {
		return nil, fmt.Errorf("%w: cannot check friendship status with yourself", ErrInvalidInput)
	}

	other, err := s.users.FindByID(ctx, otherID)
	if err != nil {
		return nil, err
	}
	if other == nil {
		return nil, ErrUserNotFound
	}

	friends, err := s.friends.AreFriends(ctx, actorID, otherID)
	if err != nil {
		return nil, err
	}
	if friends {
		return &FriendshipStatusResponse{
			UserID: otherID.Hex(),
			Status: model.RelationFriends,
		}, nil
	}

	outgoing, err := s.friends.FindPending(ctx, actorID, otherID)
	if err != nil {
		return nil, err
	}
	if outgoing != nil {
		requestID := outgoing.ID.Hex()
		return &FriendshipStatusResponse{
			UserID:    otherID.Hex(),
			Status:    model.RelationRequestSent,
			RequestID: &requestID,
		}, nil
	}

	incoming, err := s.friends.FindPending(ctx, otherID, actorID)
	if err != nil {
		return nil, err
	}
	if incoming != nil {
		requestID := incoming.ID.Hex()
		return &FriendshipStatusResponse{
			UserID:    otherID.Hex(),
			Status:    model.RelationRequestReceived,
			RequestID: &requestID,
		}, nil
	}

	return &FriendshipStatusResponse{
		UserID: otherID.Hex(),
		Status: model.RelationNone,
	}, nil
}

func (s *Service) usersByID(ctx context.Context, ids []bson.ObjectID) (map[string]*authmodel.User, error) {
	users, err := s.users.FindByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*authmodel.User, len(users))
	for _, user := range users {
		out[user.ID.Hex()] = user
	}
	return out, nil
}

func toFriendRequestResponse(req *model.FriendRequest) *FriendRequestResponse {
	return &FriendRequestResponse{
		ID:         req.ID.Hex(),
		SenderID:   req.SenderID.Hex(),
		ReceiverID: req.ReceiverID.Hex(),
		Status:     req.Status,
		CreatedAt:  req.CreatedAt,
		UpdatedAt:  req.UpdatedAt,
	}
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	v := value
	return &v
}

func otherUserID(fs model.Friendship, userID bson.ObjectID) bson.ObjectID {
	if fs.UserLow == userID {
		return fs.UserHigh
	}
	return fs.UserLow
}

func parseObjectID(raw, field string) (bson.ObjectID, error) {
	if raw == "" {
		return bson.ObjectID{}, fmt.Errorf("%w: %s is required", ErrInvalidInput, field)
	}
	oid, err := bson.ObjectIDFromHex(raw)
	if err != nil {
		return bson.ObjectID{}, fmt.Errorf("%w: %s must be a valid ObjectID", ErrInvalidInput, field)
	}
	return oid, nil
}

func parsePagination(limitRaw, offsetRaw string) (int64, int64, error) {
	limit := defaultFriendsLimit
	if limitRaw != "" {
		parsed, err := strconv.ParseInt(limitRaw, 10, 64)
		if err != nil || parsed < 1 {
			return 0, 0, fmt.Errorf("%w: limit must be a positive integer", ErrInvalidInput)
		}
		if parsed > maxFriendsLimit {
			parsed = maxFriendsLimit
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

func mapRepoError(err error) error {
	switch {
	case errors.Is(err, friendsrepo.ErrRequestNotFound):
		return ErrRequestNotFound
	case errors.Is(err, friendsrepo.ErrFriendshipNotFound):
		return ErrFriendshipNotFound
	case errors.Is(err, friendsrepo.ErrNotPending):
		return ErrNotPending
	case errors.Is(err, friendsrepo.ErrForbidden):
		return ErrForbidden
	case errors.Is(err, friendsrepo.ErrDuplicatePending):
		return ErrRequestAlreadyPending
	case errors.Is(err, friendsrepo.ErrDuplicateFriendship):
		return ErrAlreadyFriends
	default:
		return err
	}
}
