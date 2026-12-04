package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"apis.iuqt/internal/modules/live/model"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const (
	callsCollection          = "calls"
	webhookEventsCollection  = "livekit_webhook_events"
)

var (
	// ErrCallNotFound is returned when a call document is missing.
	ErrCallNotFound = errors.New("call not found")
	// ErrConflict is returned when a conditional update does not match.
	ErrConflict = errors.New("call state conflict")
	// ErrDuplicateClientRequest is returned for duplicate idempotent starts.
	ErrDuplicateClientRequest = errors.New("duplicate client request")
)

// Repository provides MongoDB access for calls.
type Repository struct {
	calls    *mongo.Collection
	webhooks *mongo.Collection
}

// New creates a call repository.
func New(db *mongo.Database) *Repository {
	return &Repository{
		calls:    db.Collection(callsCollection),
		webhooks: db.Collection(webhookEventsCollection),
	}
}

// EnsureIndexes creates indexes required for calls.
func (r *Repository) EnsureIndexes(ctx context.Context) error {
	_, err := r.calls.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "participant_user_ids", Value: 1}, {Key: "created_at", Value: -1}},
		Options: options.Index().SetName("idx_calls_participants_created"),
	})
	if err != nil {
		return fmt.Errorf("ensure calls participants created index: %w", err)
	}

	_, err = r.calls.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "participant_user_ids", Value: 1}, {Key: "status", Value: 1}},
		Options: options.Index().SetName("idx_calls_participants_status"),
	})
	if err != nil {
		return fmt.Errorf("ensure calls participants status index: %w", err)
	}

	_, err = r.calls.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "livekit_room_name", Value: 1}},
		Options: options.Index().SetUnique(true).SetName("uniq_calls_livekit_room"),
	})
	if err != nil {
		return fmt.Errorf("ensure calls livekit room unique index: %w", err)
	}

	_, err = r.calls.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "conversation_id", Value: 1},
			{Key: "status", Value: 1},
			{Key: "created_at", Value: -1},
		},
		Options: options.Index().SetName("idx_calls_conversation_status_created"),
	})
	if err != nil {
		return fmt.Errorf("ensure calls conversation index: %w", err)
	}

	_, err = r.calls.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "ringing_expires_at", Value: 1}},
		Options: options.Index().
			SetName("idx_calls_ringing_expires").
			SetPartialFilterExpression(bson.M{"status": model.CallStatusRinging}),
	})
	if err != nil {
		return fmt.Errorf("ensure calls ringing expires index: %w", err)
	}

	_, err = r.calls.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "created_by", Value: 1},
			{Key: "client_request_id", Value: 1},
		},
		Options: options.Index().
			SetUnique(true).
			SetName("uniq_calls_creator_client_request").
			SetPartialFilterExpression(bson.M{
				"client_request_id": bson.M{"$type": "string", "$gt": ""},
			}),
	})
	if err != nil {
		return fmt.Errorf("ensure calls client request unique index: %w", err)
	}

	_, err = r.webhooks.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "event_id", Value: 1}},
		Options: options.Index().SetUnique(true).SetName("uniq_webhook_event_id"),
	})
	if err != nil {
		return fmt.Errorf("ensure webhook event unique index: %w", err)
	}

	return nil
}

// Insert creates a new call document.
func (r *Repository) Insert(ctx context.Context, call *model.Call) (*model.Call, error) {
	if call.ID.IsZero() {
		call.ID = bson.NewObjectID()
	}
	_, err := r.calls.InsertOne(ctx, call)
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return nil, ErrDuplicateClientRequest
		}
		return nil, fmt.Errorf("insert call: %w", err)
	}
	return call, nil
}

// FindByID returns a call by id.
func (r *Repository) FindByID(ctx context.Context, id bson.ObjectID) (*model.Call, error) {
	var call model.Call
	err := r.calls.FindOne(ctx, bson.M{"_id": id}).Decode(&call)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find call: %w", err)
	}
	return &call, nil
}

// FindByClientRequest returns an existing call for idempotent start.
func (r *Repository) FindByClientRequest(ctx context.Context, createdBy bson.ObjectID, clientRequestID string) (*model.Call, error) {
	if clientRequestID == "" {
		return nil, nil
	}
	var call model.Call
	err := r.calls.FindOne(ctx, bson.M{
		"created_by":        createdBy,
		"client_request_id": clientRequestID,
	}).Decode(&call)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find call by client request: %w", err)
	}
	return &call, nil
}

// FindByRoomName maps a LiveKit room to a call.
func (r *Repository) FindByRoomName(ctx context.Context, roomName string) (*model.Call, error) {
	var call model.Call
	err := r.calls.FindOne(ctx, bson.M{"livekit_room_name": roomName}).Decode(&call)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find call by room: %w", err)
	}
	return &call, nil
}

// FindActiveForUser returns a ringing or active call where the user is still
// ringing or joined. Declined / missed / left / busy invitees must not block
// new calls or appear as the user's restore target.
func (r *Repository) FindActiveForUser(ctx context.Context, userID bson.ObjectID) (*model.Call, error) {
	var call model.Call
	err := r.calls.FindOne(ctx, bson.M{
		"status": bson.M{"$in": []string{model.CallStatusRinging, model.CallStatusActive}},
		"participants": bson.M{
			"$elemMatch": bson.M{
				"user_id": userID,
				"status": bson.M{"$in": []string{
					model.ParticipantStatusRinging,
					model.ParticipantStatusJoined,
				}},
			},
		},
	}, options.FindOne().SetSort(bson.D{{Key: "created_at", Value: -1}})).Decode(&call)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find active call: %w", err)
	}
	return &call, nil
}

// ReplaceIfVersion updates the whole call when version matches (optimistic lock).
func (r *Repository) ReplaceIfVersion(ctx context.Context, call *model.Call, expectedVersion int) (*model.Call, error) {
	call.Version = expectedVersion + 1
	call.UpdatedAt = time.Now().UTC()
	res, err := r.calls.ReplaceOne(ctx, bson.M{
		"_id":     call.ID,
		"version": expectedVersion,
	}, call)
	if err != nil {
		return nil, fmt.Errorf("replace call: %w", err)
	}
	if res.MatchedCount == 0 {
		return nil, ErrConflict
	}
	return call, nil
}

// ListHistory returns paginated calls for a user with optional filter.
func (r *Repository) ListHistory(ctx context.Context, userID bson.ObjectID, filter string, limit, offset int64) ([]model.Call, int64, error) {
	q := bson.M{"participant_user_ids": userID}
	switch filter {
	case "missed":
		q["ended_reason"] = model.EndedReasonMissed
	case "group":
		q["type"] = model.CallTypeGroup
	case "incoming":
		q["created_by"] = bson.M{"$ne": userID}
		q["type"] = model.CallTypePrivate
	case "outgoing":
		q["created_by"] = userID
		q["type"] = model.CallTypePrivate
	case "", "all":
		// no extra filter
	default:
		return nil, 0, fmt.Errorf("unsupported history filter %q", filter)
	}

	total, err := r.calls.CountDocuments(ctx, q)
	if err != nil {
		return nil, 0, fmt.Errorf("count call history: %w", err)
	}

	opts := options.Find().
		SetSort(bson.D{{Key: "created_at", Value: -1}}).
		SetLimit(limit).
		SetSkip(offset)
	cur, err := r.calls.Find(ctx, q, opts)
	if err != nil {
		return nil, 0, fmt.Errorf("list call history: %w", err)
	}
	defer cur.Close(ctx)

	var items []model.Call
	if err := cur.All(ctx, &items); err != nil {
		return nil, 0, fmt.Errorf("decode call history: %w", err)
	}
	if items == nil {
		items = []model.Call{}
	}
	return items, total, nil
}

// ListExpiredRinging returns calls that still have unanswered ringing past expire time.
// Includes private calls in status=ringing and active group calls with ringing invitees
// (group calls become active when the starter joins, so invitees would otherwise never time out).
func (r *Repository) ListExpiredRinging(ctx context.Context, now time.Time, limit int64) ([]model.Call, error) {
	opts := options.Find().SetLimit(limit).SetSort(bson.D{{Key: "ringing_expires_at", Value: 1}})
	cur, err := r.calls.Find(ctx, bson.M{
		"ringing_expires_at": bson.M{"$lte": now},
		"$or": []bson.M{
			{"status": model.CallStatusRinging},
			{
				"status": model.CallStatusActive,
				"type":   model.CallTypeGroup,
				"participants": bson.M{
					"$elemMatch": bson.M{"status": model.ParticipantStatusRinging},
				},
			},
		},
	}, opts)
	if err != nil {
		return nil, fmt.Errorf("list expired ringing: %w", err)
	}
	defer cur.Close(ctx)
	var items []model.Call
	if err := cur.All(ctx, &items); err != nil {
		return nil, fmt.Errorf("decode expired ringing: %w", err)
	}
	return items, nil
}

// TryRecordWebhookEvent stores an event id for idempotency. Returns false if duplicate.
func (r *Repository) TryRecordWebhookEvent(ctx context.Context, eventID string) (bool, error) {
	if eventID == "" {
		return true, nil
	}
	_, err := r.webhooks.InsertOne(ctx, bson.M{
		"event_id":   eventID,
		"created_at": time.Now().UTC(),
	})
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return false, nil
		}
		return false, fmt.Errorf("record webhook event: %w", err)
	}
	return true, nil
}
