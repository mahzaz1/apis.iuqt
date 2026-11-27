package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"apis.iuqt/internal/modules/friends/model"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const (
	friendRequestsCollection = "friend_requests"
	friendshipsCollection    = "friendships"
)

var (
	// ErrDuplicatePending is returned when a pending request already exists for the pair.
	ErrDuplicatePending = errors.New("friend request already pending")
	// ErrDuplicateFriendship is returned when the friendship already exists.
	ErrDuplicateFriendship = errors.New("friendship already exists")
	// ErrRequestNotFound is returned when a friend request document is missing.
	ErrRequestNotFound = errors.New("friend request not found")
	// ErrFriendshipNotFound is returned when no friendship exists between the users.
	ErrFriendshipNotFound = errors.New("friendship not found")
	// ErrNotPending is returned when a request is not in pending status.
	ErrNotPending = errors.New("friend request is not pending")
	// ErrForbidden is returned when the actor is not allowed to modify the request.
	ErrForbidden = errors.New("forbidden")
)

// Repository provides MongoDB access for friendship data.
type Repository struct {
	client   *mongo.Client
	requests *mongo.Collection
	friends  *mongo.Collection
}

// New creates a friends repository bound to the given database.
func New(db *mongo.Database) *Repository {
	return &Repository{
		client:   db.Client(),
		requests: db.Collection(friendRequestsCollection),
		friends:  db.Collection(friendshipsCollection),
	}
}

// EnsureIndexes creates indexes required for friend request and friendship data.
func (r *Repository) EnsureIndexes(ctx context.Context) error {
	_, err := r.requests.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "sender_id", Value: 1},
			{Key: "receiver_id", Value: 1},
		},
		Options: options.Index().
			SetUnique(true).
			SetName("uniq_pending_sender_receiver").
			SetPartialFilterExpression(bson.M{"status": model.StatusPending}),
	})
	if err != nil {
		return fmt.Errorf("ensure friend_requests pending unique index: %w", err)
	}

	_, err = r.requests.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "receiver_id", Value: 1},
			{Key: "status", Value: 1},
			{Key: "created_at", Value: -1},
		},
		Options: options.Index().SetName("idx_receiver_status_created"),
	})
	if err != nil {
		return fmt.Errorf("ensure friend_requests receiver status index: %w", err)
	}

	_, err = r.requests.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "sender_id", Value: 1},
			{Key: "status", Value: 1},
			{Key: "created_at", Value: -1},
		},
		Options: options.Index().SetName("idx_sender_status_created"),
	})
	if err != nil {
		return fmt.Errorf("ensure friend_requests sender status index: %w", err)
	}

	_, err = r.friends.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "user_low", Value: 1},
			{Key: "user_high", Value: 1},
		},
		Options: options.Index().SetUnique(true).SetName("uniq_friendship_pair"),
	})
	if err != nil {
		return fmt.Errorf("ensure friendships unique pair index: %w", err)
	}

	_, err = r.friends.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "user_low", Value: 1}, {Key: "created_at", Value: -1}},
		Options: options.Index().SetName("idx_friendships_user_low_created"),
	})
	if err != nil {
		return fmt.Errorf("ensure friendships user_low index: %w", err)
	}

	_, err = r.friends.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "user_high", Value: 1}, {Key: "created_at", Value: -1}},
		Options: options.Index().SetName("idx_friendships_user_high_created"),
	})
	if err != nil {
		return fmt.Errorf("ensure friendships user_high index: %w", err)
	}

	return nil
}

// FindByID returns a friend request by ID.
func (r *Repository) FindByID(ctx context.Context, id bson.ObjectID) (*model.FriendRequest, error) {
	return r.findOneRequest(ctx, bson.M{"_id": id})
}

// FindPending finds a pending request from sender to receiver.
func (r *Repository) FindPending(ctx context.Context, senderID, receiverID bson.ObjectID) (*model.FriendRequest, error) {
	return r.findOneRequest(ctx, bson.M{
		"sender_id":   senderID,
		"receiver_id": receiverID,
		"status":      model.StatusPending,
	})
}

// ListPendingByReceiver returns pending requests received by the user, newest first.
func (r *Repository) ListPendingByReceiver(ctx context.Context, receiverID bson.ObjectID) ([]model.FriendRequest, error) {
	return r.listRequests(ctx, bson.M{
		"receiver_id": receiverID,
		"status":      model.StatusPending,
	})
}

// ListPendingBySender returns pending requests sent by the user, newest first.
func (r *Repository) ListPendingBySender(ctx context.Context, senderID bson.ObjectID) ([]model.FriendRequest, error) {
	return r.listRequests(ctx, bson.M{
		"sender_id": senderID,
		"status":    model.StatusPending,
	})
}

// AreFriends reports whether a friendship exists between the two users.
func (r *Repository) AreFriends(ctx context.Context, userA, userB bson.ObjectID) (bool, error) {
	fs, err := r.FindFriendship(ctx, userA, userB)
	if err != nil {
		return false, err
	}
	return fs != nil, nil
}

// FriendIDsAmong returns the subset of otherIDs that currently share a friendship with userID.
// One query for the whole set — used by chat list to attach can_message without N round-trips.
func (r *Repository) FriendIDsAmong(ctx context.Context, userID bson.ObjectID, otherIDs []bson.ObjectID) (map[string]bool, error) {
	out := make(map[string]bool, len(otherIDs))
	if len(otherIDs) == 0 {
		return out, nil
	}

	seen := make(map[string]struct{}, len(otherIDs))
	pairs := make([]bson.M, 0, len(otherIDs))
	for _, other := range otherIDs {
		if other == userID {
			continue
		}
		key := other.Hex()
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		low, high := model.OrderedUserPair(userID, other)
		pairs = append(pairs, bson.M{"user_low": low, "user_high": high})
	}
	if len(pairs) == 0 {
		return out, nil
	}

	cursor, err := r.friends.Find(ctx, bson.M{"$or": pairs})
	if err != nil {
		return nil, fmt.Errorf("find friendships among: %w", err)
	}
	defer cursor.Close(ctx)

	for cursor.Next(ctx) {
		var fs model.Friendship
		if err := cursor.Decode(&fs); err != nil {
			return nil, fmt.Errorf("decode friendship: %w", err)
		}
		friendID := fs.UserHigh
		if fs.UserLow != userID {
			friendID = fs.UserLow
		}
		out[friendID.Hex()] = true
	}
	if err := cursor.Err(); err != nil {
		return nil, fmt.Errorf("iterate friendships among: %w", err)
	}
	return out, nil
}

// FindFriendship returns the friendship document for the user pair, if any.
func (r *Repository) FindFriendship(ctx context.Context, userA, userB bson.ObjectID) (*model.Friendship, error) {
	low, high := model.OrderedUserPair(userA, userB)
	var fs model.Friendship
	err := r.friends.FindOne(ctx, bson.M{"user_low": low, "user_high": high}).Decode(&fs)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find friendship: %w", err)
	}
	return &fs, nil
}

// CreatePending inserts a new pending friend request.
func (r *Repository) CreatePending(ctx context.Context, senderID, receiverID bson.ObjectID) (*model.FriendRequest, error) {
	now := time.Now().UTC()
	req := &model.FriendRequest{
		SenderID:   senderID,
		ReceiverID: receiverID,
		Status:     model.StatusPending,
		CreatedAt:  now,
		UpdatedAt:  now,
	}

	result, err := r.requests.InsertOne(ctx, req)
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return nil, ErrDuplicatePending
		}
		return nil, fmt.Errorf("insert friend request: %w", err)
	}
	if oid, ok := result.InsertedID.(bson.ObjectID); ok {
		req.ID = oid
	}
	return req, nil
}

// AcceptRequest marks a pending request accepted and creates the unique friendship.
// Uses a MongoDB transaction when available; otherwise applies a safe sequential fallback.
func (r *Repository) AcceptRequest(ctx context.Context, requestID, actorID bson.ObjectID) (*model.FriendRequest, *model.Friendship, error) {
	var (
		accepted *model.FriendRequest
		fs       *model.Friendship
	)

	err := r.withTransactionOrFallback(ctx, func(txCtx context.Context) error {
		req, err := r.updatePendingStatus(txCtx, requestID, actorID, true, model.StatusAccepted)
		if err != nil {
			return err
		}
		friendship, err := r.createFriendship(txCtx, req.SenderID, req.ReceiverID)
		if err != nil {
			if errors.Is(err, ErrDuplicateFriendship) {
				friendship, err = r.FindFriendship(txCtx, req.SenderID, req.ReceiverID)
				if err != nil {
					return err
				}
				if friendship == nil {
					return fmt.Errorf("friendship missing after duplicate")
				}
				accepted = req
				fs = friendship
				return nil
			}
			// Best-effort revert so a failed friendship insert does not leave a stuck accepted request.
			_, _ = r.requests.UpdateOne(txCtx, bson.M{"_id": req.ID, "status": model.StatusAccepted}, bson.M{
				"$set": bson.M{
					"status":     model.StatusPending,
					"updated_at": time.Now().UTC(),
				},
			})
			return err
		}
		accepted = req
		fs = friendship
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return accepted, fs, nil
}

// RejectRequest marks a pending request rejected. Only the receiver may reject.
func (r *Repository) RejectRequest(ctx context.Context, requestID, receiverID bson.ObjectID) (*model.FriendRequest, error) {
	return r.updatePendingStatus(ctx, requestID, receiverID, true, model.StatusRejected)
}

// CancelRequest marks a pending request cancelled. Only the sender may cancel.
func (r *Repository) CancelRequest(ctx context.Context, requestID, senderID bson.ObjectID) (*model.FriendRequest, error) {
	return r.updatePendingStatus(ctx, requestID, senderID, false, model.StatusCancelled)
}

// RemoveFriendship deletes the friendship and marks any accepted requests between the pair as removed.
func (r *Repository) RemoveFriendship(ctx context.Context, userA, userB bson.ObjectID) error {
	return r.withTransactionOrFallback(ctx, func(txCtx context.Context) error {
		low, high := model.OrderedUserPair(userA, userB)
		result, err := r.friends.DeleteOne(txCtx, bson.M{"user_low": low, "user_high": high})
		if err != nil {
			return fmt.Errorf("delete friendship: %w", err)
		}
		if result.DeletedCount == 0 {
			return ErrFriendshipNotFound
		}

		now := time.Now().UTC()
		_, err = r.requests.UpdateMany(txCtx, bson.M{
			"status": model.StatusAccepted,
			"$or": []bson.M{
				{"sender_id": userA, "receiver_id": userB},
				{"sender_id": userB, "receiver_id": userA},
			},
		}, bson.M{
			"$set": bson.M{
				"status":     model.StatusRemoved,
				"updated_at": now,
			},
		})
		if err != nil {
			return fmt.Errorf("mark accepted requests removed: %w", err)
		}
		return nil
	})
}

// ListFriendUserIDs returns every user ID currently friends with userID.
func (r *Repository) ListFriendUserIDs(ctx context.Context, userID bson.ObjectID) ([]bson.ObjectID, error) {
	cursor, err := r.friends.Find(ctx, bson.M{
		"$or": []bson.M{
			{"user_low": userID},
			{"user_high": userID},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("list friend user ids: %w", err)
	}
	defer cursor.Close(ctx)

	out := make([]bson.ObjectID, 0)
	for cursor.Next(ctx) {
		var fs model.Friendship
		if err := cursor.Decode(&fs); err != nil {
			return nil, fmt.Errorf("decode friendship: %w", err)
		}
		friendID := fs.UserHigh
		if fs.UserLow != userID {
			friendID = fs.UserLow
		}
		out = append(out, friendID)
	}
	if err := cursor.Err(); err != nil {
		return nil, fmt.Errorf("iterate friend user ids: %w", err)
	}
	return out, nil
}

// ListFriendships returns friendships involving the user, newest first, with pagination.
func (r *Repository) ListFriendships(ctx context.Context, userID bson.ObjectID, limit, offset int64) ([]model.Friendship, int64, error) {
	filter := bson.M{
		"$or": []bson.M{
			{"user_low": userID},
			{"user_high": userID},
		},
	}

	total, err := r.friends.CountDocuments(ctx, filter)
	if err != nil {
		return nil, 0, fmt.Errorf("count friendships: %w", err)
	}

	opts := options.Find().
		SetSort(bson.D{{Key: "created_at", Value: -1}}).
		SetLimit(limit).
		SetSkip(offset)

	cursor, err := r.friends.Find(ctx, filter, opts)
	if err != nil {
		return nil, 0, fmt.Errorf("list friendships: %w", err)
	}
	defer cursor.Close(ctx)

	var items []model.Friendship
	for cursor.Next(ctx) {
		var fs model.Friendship
		if err := cursor.Decode(&fs); err != nil {
			return nil, 0, fmt.Errorf("decode friendship: %w", err)
		}
		items = append(items, fs)
	}
	if err := cursor.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate friendships: %w", err)
	}
	if items == nil {
		items = []model.Friendship{}
	}
	return items, total, nil
}

func (r *Repository) updatePendingStatus(ctx context.Context, requestID, actorID bson.ObjectID, actorIsReceiver bool, newStatus string) (*model.FriendRequest, error) {
	filter := bson.M{
		"_id":    requestID,
		"status": model.StatusPending,
	}
	if actorIsReceiver {
		filter["receiver_id"] = actorID
	} else {
		filter["sender_id"] = actorID
	}

	now := time.Now().UTC()
	opts := options.FindOneAndUpdate().SetReturnDocument(options.After)
	var updated model.FriendRequest
	err := r.requests.FindOneAndUpdate(ctx, filter, bson.M{
		"$set": bson.M{
			"status":     newStatus,
			"updated_at": now,
		},
	}, opts).Decode(&updated)
	if errors.Is(err, mongo.ErrNoDocuments) {
		existing, findErr := r.FindByID(ctx, requestID)
		if findErr != nil {
			return nil, findErr
		}
		if existing == nil {
			return nil, ErrRequestNotFound
		}
		if existing.Status != model.StatusPending {
			return nil, ErrNotPending
		}
		// Exists and pending, but actor is not the required party.
		return nil, ErrForbidden
	}
	if err != nil {
		return nil, fmt.Errorf("update friend request status: %w", err)
	}
	return &updated, nil
}

func (r *Repository) createFriendship(ctx context.Context, userA, userB bson.ObjectID) (*model.Friendship, error) {
	low, high := model.OrderedUserPair(userA, userB)
	fs := &model.Friendship{
		UserLow:   low,
		UserHigh:  high,
		CreatedAt: time.Now().UTC(),
	}
	result, err := r.friends.InsertOne(ctx, fs)
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return nil, ErrDuplicateFriendship
		}
		return nil, fmt.Errorf("insert friendship: %w", err)
	}
	if oid, ok := result.InsertedID.(bson.ObjectID); ok {
		fs.ID = oid
	}
	return fs, nil
}

func (r *Repository) listRequests(ctx context.Context, filter bson.M) ([]model.FriendRequest, error) {
	opts := options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}})
	cursor, err := r.requests.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("list friend requests: %w", err)
	}
	defer cursor.Close(ctx)

	var items []model.FriendRequest
	for cursor.Next(ctx) {
		var req model.FriendRequest
		if err := cursor.Decode(&req); err != nil {
			return nil, fmt.Errorf("decode friend request: %w", err)
		}
		items = append(items, req)
	}
	if err := cursor.Err(); err != nil {
		return nil, fmt.Errorf("iterate friend requests: %w", err)
	}
	if items == nil {
		items = []model.FriendRequest{}
	}
	return items, nil
}

func (r *Repository) findOneRequest(ctx context.Context, filter bson.M) (*model.FriendRequest, error) {
	var req model.FriendRequest
	err := r.requests.FindOne(ctx, filter).Decode(&req)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find friend request: %w", err)
	}
	return &req, nil
}

func (r *Repository) withTransactionOrFallback(ctx context.Context, fn func(context.Context) error) error {
	session, err := r.client.StartSession()
	if err != nil {
		return fn(ctx)
	}
	defer session.EndSession(ctx)

	_, err = session.WithTransaction(ctx, func(sessCtx context.Context) (any, error) {
		return nil, fn(sessCtx)
	})
	if err == nil {
		return nil
	}
	if isTransactionUnsupported(err) {
		return fn(ctx)
	}
	return err
}

func isTransactionUnsupported(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "transaction numbers are only allowed") ||
		strings.Contains(msg, "transactions are not supported") ||
		strings.Contains(msg, "replica set member or mongos")
}
