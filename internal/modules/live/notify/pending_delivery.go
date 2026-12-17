package notify

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const pendingDeliveryCollection = "push_delivery_pending"

// PendingDelivery tracks an offline message push awaiting device 送达 confirmation.
type PendingDelivery struct {
	ID              bson.ObjectID `bson:"_id,omitempty"`
	JPushMsgID      string        `bson:"jpush_msg_id"`
	RegistrationIDs []string      `bson:"registration_ids"`
	MessageID       bson.ObjectID `bson:"message_id"`
	RecipientID     bson.ObjectID `bson:"recipient_id"`
	ConversationID  bson.ObjectID `bson:"conversation_id"`
	Group           bool          `bson:"group"`
	CreatedAt       time.Time     `bson:"created_at"`
	NextCheckAt     time.Time     `bson:"next_check_at,omitempty"`
	LastCheckedAt   time.Time     `bson:"last_checked_at,omitempty"`
	CheckAttempts   int           `bson:"check_attempts"`
}

// PendingDeliveryStore persists pending push→delivered confirmations.
type PendingDeliveryStore struct {
	col *mongo.Collection
}

// NewPendingDeliveryStore creates a store on the given database.
func NewPendingDeliveryStore(db *mongo.Database) *PendingDeliveryStore {
	if db == nil {
		return nil
	}
	return &PendingDeliveryStore{col: db.Collection(pendingDeliveryCollection)}
}

// EnsureIndexes creates indexes for polling and TTL cleanup.
func (s *PendingDeliveryStore) EnsureIndexes(ctx context.Context) error {
	if s == nil || s.col == nil {
		return nil
	}
	_, err := s.col.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "created_at", Value: 1}},
		Options: options.Index().SetExpireAfterSeconds(48 * 3600).SetName("ttl_created_at"),
	})
	if err != nil {
		return fmt.Errorf("ensure push pending ttl: %w", err)
	}
	_, err = s.col.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "jpush_msg_id", Value: 1}, {Key: "message_id", Value: 1}},
		Options: options.Index().SetName("idx_jpush_msg"),
	})
	if err != nil {
		return fmt.Errorf("ensure push pending jpush idx: %w", err)
	}
	_, err = s.col.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "next_check_at", Value: 1}},
		Options: options.Index().SetName("idx_next_check"),
	})
	if err != nil {
		return fmt.Errorf("ensure push pending next_check idx: %w", err)
	}
	return nil
}

// Insert stores a pending confirmation row.
func (s *PendingDeliveryStore) Insert(ctx context.Context, row PendingDelivery) error {
	if s == nil || s.col == nil {
		return nil
	}
	if row.ID.IsZero() {
		row.ID = bson.NewObjectID()
	}
	if row.CreatedAt.IsZero() {
		row.CreatedAt = time.Now().UTC()
	}
	_, err := s.col.InsertOne(ctx, row)
	if err != nil {
		return fmt.Errorf("insert pending push delivery: %w", err)
	}
	return nil
}

// ListDue returns pending rows whose next_check_at is due.
func (s *PendingDeliveryStore) ListDue(ctx context.Context, limit int64) ([]PendingDelivery, error) {
	if s == nil || s.col == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 50
	}
	now := time.Now().UTC()
	filter := bson.M{
		"$or": []bson.M{
			{"next_check_at": bson.M{"$lte": now}},
			{"next_check_at": bson.M{"$exists": false}},
			{"next_check_at": time.Time{}},
		},
	}
	opts := options.Find().SetSort(bson.D{{Key: "next_check_at", Value: 1}, {Key: "created_at", Value: 1}}).SetLimit(limit)
	cur, err := s.col.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("list pending push delivery: %w", err)
	}
	defer cur.Close(ctx)
	var out []PendingDelivery
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode pending push delivery: %w", err)
	}
	return out, nil
}

// MarkChecked bumps check metadata and schedules the next poll.
func (s *PendingDeliveryStore) MarkChecked(ctx context.Context, id bson.ObjectID, nextDelay time.Duration) error {
	if s == nil || s.col == nil || id.IsZero() {
		return nil
	}
	if nextDelay <= 0 {
		nextDelay = 30 * time.Second
	}
	now := time.Now().UTC()
	_, err := s.col.UpdateByID(ctx, id, bson.M{
		"$set": bson.M{
			"last_checked_at": now,
			"next_check_at":   now.Add(nextDelay),
		},
		"$inc": bson.M{"check_attempts": 1},
	})
	return err
}

// Delete removes a pending row after confirmation or abandon.
func (s *PendingDeliveryStore) Delete(ctx context.Context, id bson.ObjectID) error {
	if s == nil || s.col == nil || id.IsZero() {
		return nil
	}
	_, err := s.col.DeleteOne(ctx, bson.M{"_id": id})
	return err
}

// FindByMessage finds pending rows for a chat message (callback path).
func (s *PendingDeliveryStore) FindByMessage(ctx context.Context, messageID, recipientID bson.ObjectID) (*PendingDelivery, error) {
	if s == nil || s.col == nil || messageID.IsZero() {
		return nil, nil
	}
	filter := bson.M{"message_id": messageID}
	if !recipientID.IsZero() {
		filter["recipient_id"] = recipientID
	}
	var row PendingDelivery
	err := s.col.FindOne(ctx, filter).Decode(&row)
	if err == mongo.ErrNoDocuments {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// FindByJPushMsgID finds a pending row by provider msg_id (exact callback/report path).
func (s *PendingDeliveryStore) FindByJPushMsgID(ctx context.Context, jpushMsgID string, recipientID bson.ObjectID) (*PendingDelivery, error) {
	if s == nil || s.col == nil {
		return nil, nil
	}
	jpushMsgID = strings.TrimSpace(jpushMsgID)
	if jpushMsgID == "" {
		return nil, nil
	}
	filter := bson.M{"jpush_msg_id": jpushMsgID}
	if !recipientID.IsZero() {
		filter["recipient_id"] = recipientID
	}
	var row PendingDelivery
	err := s.col.FindOne(ctx, filter).Decode(&row)
	if err == mongo.ErrNoDocuments {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}
