package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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
	// ErrBlocked is returned when an action is not allowed because of a block.
	ErrBlocked = errors.New("user is blocked")
	// ErrAlreadyBlocked is returned when the target is already blocked by the actor.
	ErrAlreadyBlocked = errors.New("user already blocked")
	// ErrBlockNotFound is returned when the actor has not blocked the target.
	ErrBlockNotFound = errors.New("block not found")
	// ErrSelfBlock is returned when a user tries to block themselves.
	ErrSelfBlock = errors.New("cannot block yourself")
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
	Nickname     *string   `json:"nickname,omitempty"`
	ProfileImage *string   `json:"profile_image"`
	FriendsSince time.Time `json:"friends_since"`
}

// NicknameResponse is returned after setting a contact nickname.
type NicknameResponse struct {
	UserID   string  `json:"user_id"`
	Nickname *string `json:"nickname"`
}

// FriendsListResponse is a paginated friends list.
type FriendsListResponse struct {
	Items  []FriendItem `json:"items"`
	Limit  int64        `json:"limit"`
	Offset int64        `json:"offset"`
	Total  int64        `json:"total"`
}

// BlockedItem is a user the authenticated user has blocked.
type BlockedItem struct {
	ID           string    `json:"id"`
	Username     *string   `json:"username"`
	DisplayName  *string   `json:"display_name"`
	ProfileImage *string   `json:"profile_image"`
	BlockedAt    time.Time `json:"blocked_at"`
}

// BlockedListResponse is a paginated blocked-users list.
type BlockedListResponse struct {
	Items  []BlockedItem `json:"items"`
	Limit  int64         `json:"limit"`
	Offset int64         `json:"offset"`
	Total  int64         `json:"total"`
}

// FriendshipStatusResponse describes the relationship with another user.
type FriendshipStatusResponse struct {
	UserID    string  `json:"user_id"`
	Status    string  `json:"status"`
	RequestID *string `json:"request_id,omitempty"`
	Nickname  *string `json:"nickname,omitempty"`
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

	blocked, err := s.friends.IsBlockedEitherWay(ctx, in.SenderID, receiverID)
	if err != nil {
		return nil, err
	}
	if blocked {
		return nil, ErrBlocked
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

	existing, err := s.friends.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, ErrRequestNotFound
	}
	blocked, err := s.friends.IsBlockedEitherWay(ctx, existing.SenderID, existing.ReceiverID)
	if err != nil {
		return nil, err
	}
	if blocked {
		return nil, ErrBlocked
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
	nickByID, err := s.friends.NicknamesAmong(ctx, userID, friendIDs)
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
		if nick := nickByID[friendID.Hex()]; nick != "" {
			item.Nickname = optionalString(nick)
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

// BlockUser blocks the target user, unfriends them, and cancels pending requests.
func (s *Service) BlockUser(ctx context.Context, actorID bson.ObjectID, targetUserIDRaw string) (*BlockedItem, error) {
	targetID, err := parseObjectID(targetUserIDRaw, "user_id")
	if err != nil {
		return nil, err
	}
	if targetID == actorID {
		return nil, ErrSelfBlock
	}

	target, err := s.users.FindByID(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, ErrUserNotFound
	}

	block, err := s.friends.BlockUser(ctx, actorID, targetID)
	if err != nil {
		return nil, mapRepoError(err)
	}

	return &BlockedItem{
		ID:           targetID.Hex(),
		Username:     optionalString(target.Username),
		DisplayName:  optionalString(target.DisplayName),
		ProfileImage: optionalString(target.ProfileImage),
		BlockedAt:    block.CreatedAt,
	}, nil
}

// SetContactNickname sets or clears the actor's private nickname for another user.
// Empty nickname clears. Nickname is visible only to the actor.
func (s *Service) SetContactNickname(ctx context.Context, actorID bson.ObjectID, targetUserIDRaw, nicknameRaw string) (*NicknameResponse, error) {
	targetID, err := parseObjectID(targetUserIDRaw, "user_id")
	if err != nil {
		return nil, err
	}
	if targetID == actorID {
		return nil, fmt.Errorf("%w: cannot nickname yourself", ErrInvalidInput)
	}

	target, err := s.users.FindByID(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, ErrUserNotFound
	}

	nickname, err := normalizeContactNickname(nicknameRaw)
	if err != nil {
		return nil, err
	}

	if nickname == "" {
		if err := s.friends.DeleteContactNickname(ctx, actorID, targetID); err != nil {
			return nil, err
		}
		return &NicknameResponse{UserID: targetID.Hex(), Nickname: nil}, nil
	}

	if err := s.friends.UpsertContactNickname(ctx, actorID, targetID, nickname); err != nil {
		return nil, err
	}
	return &NicknameResponse{
		UserID:   targetID.Hex(),
		Nickname: optionalString(nickname),
	}, nil
}

// ClearContactNickname removes the actor's private nickname for another user.
func (s *Service) ClearContactNickname(ctx context.Context, actorID bson.ObjectID, targetUserIDRaw string) error {
	_, err := s.SetContactNickname(ctx, actorID, targetUserIDRaw, "")
	return err
}

// UnblockUser removes the actor's block of the target user.
func (s *Service) UnblockUser(ctx context.Context, actorID bson.ObjectID, targetUserIDRaw string) error {
	targetID, err := parseObjectID(targetUserIDRaw, "user_id")
	if err != nil {
		return err
	}
	if targetID == actorID {
		return fmt.Errorf("%w: cannot unblock yourself", ErrInvalidInput)
	}

	if err := s.friends.DeleteBlock(ctx, actorID, targetID); err != nil {
		return mapRepoError(err)
	}
	return nil
}

// ListBlocked returns users the authenticated user has blocked.
func (s *Service) ListBlocked(ctx context.Context, userID bson.ObjectID, limitRaw, offsetRaw string) (*BlockedListResponse, error) {
	limit, offset, err := parsePagination(limitRaw, offsetRaw)
	if err != nil {
		return nil, err
	}

	blocks, total, err := s.friends.ListBlocksByBlocker(ctx, userID, limit, offset)
	if err != nil {
		return nil, err
	}

	blockedIDs := make([]bson.ObjectID, 0, len(blocks))
	for _, b := range blocks {
		blockedIDs = append(blockedIDs, b.BlockedID)
	}
	usersByID, err := s.usersByID(ctx, blockedIDs)
	if err != nil {
		return nil, err
	}

	items := make([]BlockedItem, 0, len(blocks))
	for _, b := range blocks {
		item := BlockedItem{
			ID:        b.BlockedID.Hex(),
			BlockedAt: b.CreatedAt,
		}
		if user := usersByID[b.BlockedID.Hex()]; user != nil {
			item.Username = optionalString(user.Username)
			item.DisplayName = optionalString(user.DisplayName)
			item.ProfileImage = optionalString(user.ProfileImage)
		}
		items = append(items, item)
	}

	return &BlockedListResponse{
		Items:  items,
		Limit:  limit,
		Offset: offset,
		Total:  total,
	}, nil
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

	nick, err := s.friends.GetContactNickname(ctx, actorID, otherID)
	if err != nil {
		return nil, err
	}
	var nickPtr *string
	if nick != "" {
		nickPtr = optionalString(nick)
	}

	blockedByMe, blockedByOther, err := s.friends.FindBlockDirection(ctx, actorID, otherID)
	if err != nil {
		return nil, err
	}
	if blockedByMe {
		return &FriendshipStatusResponse{
			UserID:   otherID.Hex(),
			Status:   model.RelationBlocked,
			Nickname: nickPtr,
		}, nil
	}
	if blockedByOther {
		return &FriendshipStatusResponse{
			UserID:   otherID.Hex(),
			Status:   model.RelationBlockedBy,
			Nickname: nickPtr,
		}, nil
	}

	friends, err := s.friends.AreFriends(ctx, actorID, otherID)
	if err != nil {
		return nil, err
	}
	if friends {
		return &FriendshipStatusResponse{
			UserID:   otherID.Hex(),
			Status:   model.RelationFriends,
			Nickname: nickPtr,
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
			Nickname:  nickPtr,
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
			Nickname:  nickPtr,
		}, nil
	}

	return &FriendshipStatusResponse{
		UserID:   otherID.Hex(),
		Status:   model.RelationNone,
		Nickname: nickPtr,
	}, nil
}

func normalizeContactNickname(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if utf8.RuneCountInString(trimmed) > model.MaxContactNicknameLength {
		return "", fmt.Errorf("%w: nickname must be at most %d characters", ErrInvalidInput, model.MaxContactNicknameLength)
	}
	return trimmed, nil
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
	case errors.Is(err, friendsrepo.ErrDuplicateBlock):
		return ErrAlreadyBlocked
	case errors.Is(err, friendsrepo.ErrBlockNotFound):
		return ErrBlockNotFound
	default:
		return err
	}
}
