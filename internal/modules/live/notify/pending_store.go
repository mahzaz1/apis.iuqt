package notify

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const pendingCollection = "push_notify_pending"

// PendingStore persists aggregated chat notification jobs.
type PendingStore interface {
	EnsureIndexes(ctx context.Context) error
	Enqueue(ctx context.Context, in ChatEnqueueInput, debounce time.Duration) (created bool, err error)
	CancelConversation(ctx context.Context, userID bson.ObjectID, conversationID string) (int64, error)
	ClaimDue(ctx context.Context, owner string, leaseTTL time.Duration, limit int64) ([]PendingJob, error)
	Refresh(ctx context.Context, id bson.ObjectID) (*PendingJob, error)
	CompleteSent(ctx context.Context, id bson.ObjectID, owner string) (ok bool, err error)
	RequeueDirty(ctx context.Context, id bson.ObjectID, owner string, debounce time.Duration) (ok bool, err error)
	ScheduleRetry(ctx context.Context, id bson.ObjectID, owner string, attempt int, nextRun time.Time, lastErr string) (ok bool, err error)
	MarkFailed(ctx context.Context, id bson.ObjectID, owner string, lastErr string) (ok bool, err error)
	CountActive(ctx context.Context) (int64, error)
	CountByStatus(ctx context.Context) (map[string]int64, error)
}

// MongoPendingStore is the production Mongo-backed queue.
type MongoPendingStore struct {
	col *mongo.Collection
}

// NewMongoPendingStore creates a store on the given database.
func NewMongoPendingStore(db *mongo.Database) *MongoPendingStore {
	return &MongoPendingStore{col: db.Collection(pendingCollection)}
}

// EnsureIndexes creates uniqueness, poll, and TTL indexes.
func (s *MongoPendingStore) EnsureIndexes(ctx context.Context) error {
	if s == nil || s.col == nil {
		return nil
	}
	_, err := s.col.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "user_id", Value: 1},
			{Key: "conversation_id", Value: 1},
			{Key: "kind", Value: 1},
		},
		Options: options.Index().SetUnique(true).SetName("uniq_user_conv_kind"),
	})
	if err != nil {
		return fmt.Errorf("push_notify_pending uniq index: %w", err)
	}
	_, err = s.col.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "status", Value: 1},
			{Key: "next_run_at", Value: 1},
		},
		Options: options.Index().SetName("idx_status_next_run"),
	})
	if err != nil {
		return fmt.Errorf("push_notify_pending poll index: %w", err)
	}
	_, err = s.col.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "terminal_at", Value: 1}},
		Options: options.Index().SetExpireAfterSeconds(0).SetName("ttl_terminal"),
	})
	if err != nil {
		return fmt.Errorf("push_notify_pending ttl index: %w", err)
	}
	return nil
}

// Enqueue upserts the active job for user+conversation with a sliding debounce window.
func (s *MongoPendingStore) Enqueue(ctx context.Context, in ChatEnqueueInput, debounce time.Duration) (bool, error) {
	if s == nil || s.col == nil {
		return false, nil
	}
	if in.UserID.IsZero() || in.ConversationID == "" || in.LatestMessageID == "" {
		return false, nil
	}
	if debounce <= 0 {
		debounce = 2 * time.Second
	}
	now := time.Now().UTC()
	next := now.Add(debounce)
	filter := bson.M{
		"user_id":         in.UserID,
		"conversation_id": in.ConversationID,
		"kind":            JobKindChatMessage,
	}
	fields := bson.M{
		"latest_message_id": in.LatestMessageID,
		"message_type":      in.MessageType,
		"preview":           in.Preview,
		"sender_id":         in.SenderID,
		"sender_name":       in.SenderName,
		"group_name":        in.GroupName,
		"updated_at":        now,
	}

	// If currently leased, mark dirty so the worker requeues with the latest snapshot.
	dirtyFields := bson.M{}
	for k, v := range fields {
		dirtyFields[k] = v
	}
	dirtyFields["dirty"] = true
	dirtyRes, err := s.col.UpdateOne(ctx, bson.M{
		"user_id":         in.UserID,
		"conversation_id": in.ConversationID,
		"kind":            JobKindChatMessage,
		"status":          JobStatusLeased,
		"lease_until":     bson.M{"$gt": now},
	}, bson.M{
		"$set":   dirtyFields,
		"$unset": bson.M{"terminal_at": ""},
	})
	if err != nil {
		return false, fmt.Errorf("enqueue dirty pending push: %w", err)
	}
	if dirtyRes.ModifiedCount > 0 {
		return false, nil
	}

	hadActive, err := s.col.CountDocuments(ctx, bson.M{
		"user_id":         in.UserID,
		"conversation_id": in.ConversationID,
		"kind":            JobKindChatMessage,
		"status":          bson.M{"$in": []string{JobStatusPending, JobStatusLeased}},
	})
	if err != nil {
		return false, fmt.Errorf("count active pending push: %w", err)
	}

	set := bson.M{}
	for k, v := range fields {
		set[k] = v
	}
	set["status"] = JobStatusPending
	set["next_run_at"] = next
	set["dirty"] = false
	set["last_error"] = ""
	set["lease_owner"] = ""
	set["lease_until"] = time.Time{}
	set["attempt"] = 0

	update := bson.M{
		"$set": set,
		"$unset": bson.M{
			"terminal_at": "",
		},
		"$setOnInsert": bson.M{
			"_id":             bson.NewObjectID(),
			"user_id":         in.UserID,
			"conversation_id": in.ConversationID,
			"kind":            JobKindChatMessage,
			"created_at":      now,
		},
	}
	opts := options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)
	var out PendingJob
	if err := s.col.FindOneAndUpdate(ctx, filter, update, opts).Decode(&out); err != nil {
		return false, fmt.Errorf("enqueue pending push: %w", err)
	}
	return hadActive == 0, nil
}

// CancelConversation marks active jobs for the conversation cancelled (TTL cleanup later).
func (s *MongoPendingStore) CancelConversation(ctx context.Context, userID bson.ObjectID, conversationID string) (int64, error) {
	if s == nil || s.col == nil || userID.IsZero() || conversationID == "" {
		return 0, nil
	}
	now := time.Now().UTC()
	terminal := now.Add(7 * 24 * time.Hour)
	res, err := s.col.UpdateMany(ctx, bson.M{
		"user_id":         userID,
		"conversation_id": conversationID,
		"kind":            JobKindChatMessage,
		"status":          bson.M{"$in": []string{JobStatusPending, JobStatusLeased}},
	}, bson.M{
		"$set": bson.M{
			"status":      JobStatusCancelled,
			"updated_at":  now,
			"dirty":       false,
			"lease_owner": "",
			"lease_until": time.Time{},
			"terminal_at": terminal,
		},
	})
	if err != nil {
		return 0, fmt.Errorf("cancel pending push: %w", err)
	}
	return res.ModifiedCount, nil
}

// ClaimDue leases due pending jobs for processing.
func (s *MongoPendingStore) ClaimDue(ctx context.Context, owner string, leaseTTL time.Duration, limit int64) ([]PendingJob, error) {
	if s == nil || s.col == nil || owner == "" {
		return nil, nil
	}
	if leaseTTL <= 0 {
		leaseTTL = 30 * time.Second
	}
	if limit <= 0 {
		limit = 32
	}
	now := time.Now().UTC()
	out := make([]PendingJob, 0, limit)
	for i := int64(0); i < limit; i++ {
		// Claim due pending jobs, or reclaim leases abandoned after worker crash.
		filter := bson.M{
			"$or": []bson.M{
				{
					"status":      JobStatusPending,
					"next_run_at": bson.M{"$lte": now},
					"$or": []bson.M{
						{"lease_until": bson.M{"$lte": now}},
						{"lease_until": bson.M{"$exists": false}},
						{"lease_until": time.Time{}},
					},
				},
				{
					"status":      JobStatusLeased,
					"lease_until": bson.M{"$lte": now},
				},
			},
		}
		update := bson.M{
			"$set": bson.M{
				"status":      JobStatusLeased,
				"lease_owner": owner,
				"lease_until": now.Add(leaseTTL),
				"updated_at":  now,
			},
		}
		opts := options.FindOneAndUpdate().SetReturnDocument(options.After).SetSort(bson.D{{Key: "next_run_at", Value: 1}})
		var job PendingJob
		err := s.col.FindOneAndUpdate(ctx, filter, update, opts).Decode(&job)
		if err == mongo.ErrNoDocuments {
			break
		}
		if err != nil {
			return out, fmt.Errorf("claim pending push: %w", err)
		}
		out = append(out, job)
	}
	return out, nil
}

// Refresh loads the current job document.
func (s *MongoPendingStore) Refresh(ctx context.Context, id bson.ObjectID) (*PendingJob, error) {
	return s.findOne(ctx, bson.M{"_id": id})
}

func (s *MongoPendingStore) findOne(ctx context.Context, filter bson.M) (*PendingJob, error) {
	if s == nil || s.col == nil {
		return nil, nil
	}
	var job PendingJob
	err := s.col.FindOne(ctx, filter).Decode(&job)
	if err == mongo.ErrNoDocuments {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find pending push: %w", err)
	}
	return &job, nil
}

// CompleteSent marks a leased job as sent when the caller still owns the lease.
func (s *MongoPendingStore) CompleteSent(ctx context.Context, id bson.ObjectID, owner string) (bool, error) {
	return s.finish(ctx, id, owner, JobStatusSent, "", 0)
}

// RequeueDirty returns a dirty leased job to pending with a fresh debounce.
func (s *MongoPendingStore) RequeueDirty(ctx context.Context, id bson.ObjectID, owner string, debounce time.Duration) (bool, error) {
	if s == nil || s.col == nil {
		return false, nil
	}
	if debounce <= 0 {
		debounce = 2 * time.Second
	}
	now := time.Now().UTC()
	res, err := s.col.UpdateOne(ctx, bson.M{
		"_id":         id,
		"lease_owner": owner,
		"status":      JobStatusLeased,
		"dirty":       true,
	}, bson.M{
		"$set": bson.M{
			"status":      JobStatusPending,
			"dirty":       false,
			"next_run_at": now.Add(debounce),
			"lease_owner": "",
			"lease_until": time.Time{},
			"updated_at":  now,
		},
	})
	if err != nil {
		return false, fmt.Errorf("requeue dirty pending push: %w", err)
	}
	return res.ModifiedCount > 0, nil
}

// ScheduleRetry puts a leased job back to pending with backoff.
func (s *MongoPendingStore) ScheduleRetry(ctx context.Context, id bson.ObjectID, owner string, attempt int, nextRun time.Time, lastErr string) (bool, error) {
	if s == nil || s.col == nil {
		return false, nil
	}
	now := time.Now().UTC()
	res, err := s.col.UpdateOne(ctx, bson.M{
		"_id":         id,
		"lease_owner": owner,
		"status":      JobStatusLeased,
	}, bson.M{
		"$set": bson.M{
			"status":      JobStatusPending,
			"attempt":     attempt,
			"next_run_at": nextRun.UTC(),
			"last_error":  truncateErr(lastErr),
			"lease_owner": "",
			"lease_until": time.Time{},
			"updated_at":  now,
		},
	})
	if err != nil {
		return false, fmt.Errorf("retry pending push: %w", err)
	}
	return res.ModifiedCount > 0, nil
}

// MarkFailed permanently fails a leased job.
func (s *MongoPendingStore) MarkFailed(ctx context.Context, id bson.ObjectID, owner string, lastErr string) (bool, error) {
	return s.finish(ctx, id, owner, JobStatusFailed, lastErr, 7*24*time.Hour)
}

func (s *MongoPendingStore) finish(ctx context.Context, id bson.ObjectID, owner, status, lastErr string, ttl time.Duration) (bool, error) {
	if s == nil || s.col == nil {
		return false, nil
	}
	now := time.Now().UTC()
	if ttl <= 0 {
		ttl = 7 * 24 * time.Hour
	}
	terminal := now.Add(ttl)
	set := bson.M{
		"status":      status,
		"lease_owner": "",
		"lease_until": time.Time{},
		"dirty":       false,
		"updated_at":  now,
		"terminal_at": terminal,
	}
	if lastErr != "" {
		set["last_error"] = truncateErr(lastErr)
	}
	res, err := s.col.UpdateOne(ctx, bson.M{
		"_id":         id,
		"lease_owner": owner,
		"status":      JobStatusLeased,
	}, bson.M{"$set": set})
	if err != nil {
		return false, fmt.Errorf("finish pending push: %w", err)
	}
	return res.ModifiedCount > 0, nil
}

// CountActive returns pending+leased job count (backlog metric).
func (s *MongoPendingStore) CountActive(ctx context.Context) (int64, error) {
	if s == nil || s.col == nil {
		return 0, nil
	}
	n, err := s.col.CountDocuments(ctx, bson.M{
		"status": bson.M{"$in": []string{JobStatusPending, JobStatusLeased}},
	})
	if err != nil {
		return 0, fmt.Errorf("count pending push: %w", err)
	}
	return n, nil
}

// CountByStatus returns document counts grouped by status (ops health).
func (s *MongoPendingStore) CountByStatus(ctx context.Context) (map[string]int64, error) {
	out := map[string]int64{}
	if s == nil || s.col == nil {
		return out, nil
	}
	for _, status := range []string{JobStatusPending, JobStatusLeased, JobStatusSent, JobStatusCancelled, JobStatusFailed} {
		n, err := s.col.CountDocuments(ctx, bson.M{"status": status})
		if err != nil {
			return nil, fmt.Errorf("count push status %s: %w", status, err)
		}
		if n > 0 {
			out[status] = n
		}
	}
	return out, nil
}

func truncateErr(s string) string {
	const max = 240
	if len(s) <= max {
		return s
	}
	return s[:max]
}
