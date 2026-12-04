package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"apis.iuqt/internal/modules/devices/model"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const collectionName = "device_tokens"

// Repository stores device push tokens.
type Repository struct {
	col *mongo.Collection
}

// New creates a device token repository.
func New(db *mongo.Database) *Repository {
	return &Repository{col: db.Collection(collectionName)}
}

// EnsureIndexes creates device token indexes.
func (r *Repository) EnsureIndexes(ctx context.Context) error {
	_, err := r.col.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "user_id", Value: 1}, {Key: "device_id", Value: 1}},
		Options: options.Index().SetUnique(true).SetName("uniq_user_device"),
	})
	if err != nil {
		return fmt.Errorf("ensure device user+device unique index: %w", err)
	}
	_, err = r.col.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "token", Value: 1}},
		Options: options.Index().SetName("idx_device_token"),
	})
	if err != nil {
		return fmt.Errorf("ensure device token index: %w", err)
	}
	return nil
}

// Upsert creates or updates a device token for the user/device pair.
func (r *Repository) Upsert(ctx context.Context, userID bson.ObjectID, deviceID, token, platform string) (*model.DeviceToken, error) {
	now := time.Now().UTC()
	filter := bson.M{"user_id": userID, "device_id": deviceID}
	update := bson.M{
		"$set": bson.M{
			"token":      token,
			"platform":   platform,
			"updated_at": now,
		},
		"$setOnInsert": bson.M{
			"_id":        bson.NewObjectID(),
			"user_id":    userID,
			"device_id":  deviceID,
			"created_at": now,
		},
	}
	opts := options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)
	var out model.DeviceToken
	err := r.col.FindOneAndUpdate(ctx, filter, update, opts).Decode(&out)
	if err != nil {
		return nil, fmt.Errorf("upsert device token: %w", err)
	}
	return &out, nil
}

// ListByUser returns all devices for a user.
func (r *Repository) ListByUser(ctx context.Context, userID bson.ObjectID) ([]model.DeviceToken, error) {
	cur, err := r.col.Find(ctx, bson.M{"user_id": userID}, options.Find().SetSort(bson.D{{Key: "updated_at", Value: -1}}))
	if err != nil {
		return nil, fmt.Errorf("list devices: %w", err)
	}
	defer cur.Close(ctx)
	var items []model.DeviceToken
	if err := cur.All(ctx, &items); err != nil {
		return nil, fmt.Errorf("decode devices: %w", err)
	}
	if items == nil {
		items = []model.DeviceToken{}
	}
	return items, nil
}

// ListTokensByUsers returns FCM tokens for the given users.
func (r *Repository) ListTokensByUsers(ctx context.Context, userIDs []bson.ObjectID) ([]model.DeviceToken, error) {
	if len(userIDs) == 0 {
		return nil, nil
	}
	cur, err := r.col.Find(ctx, bson.M{"user_id": bson.M{"$in": userIDs}})
	if err != nil {
		return nil, fmt.Errorf("list tokens by users: %w", err)
	}
	defer cur.Close(ctx)
	var items []model.DeviceToken
	if err := cur.All(ctx, &items); err != nil {
		return nil, fmt.Errorf("decode tokens: %w", err)
	}
	return items, nil
}

// Delete removes a device for the user.
func (r *Repository) Delete(ctx context.Context, userID bson.ObjectID, deviceID string) error {
	res, err := r.col.DeleteOne(ctx, bson.M{"user_id": userID, "device_id": deviceID})
	if err != nil {
		return fmt.Errorf("delete device: %w", err)
	}
	if res.DeletedCount == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteByToken removes devices with an invalid FCM token.
func (r *Repository) DeleteByToken(ctx context.Context, token string) error {
	_, err := r.col.DeleteMany(ctx, bson.M{"token": token})
	if err != nil {
		return fmt.Errorf("delete by token: %w", err)
	}
	return nil
}

// ErrNotFound is returned when a device does not exist.
var ErrNotFound = errors.New("device not found")
