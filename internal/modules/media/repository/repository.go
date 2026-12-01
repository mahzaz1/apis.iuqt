package repository

import (
	"context"
	"errors"
	"fmt"

	"apis.iuqt/internal/modules/media/model"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const mediaCollection = "media"

// Repository provides MongoDB access for media metadata.
type Repository struct {
	media *mongo.Collection
}

// New creates a media repository bound to the given database.
func New(db *mongo.Database) *Repository {
	return &Repository{media: db.Collection(mediaCollection)}
}

// EnsureIndexes creates indexes required for media metadata lookups.
func (r *Repository) EnsureIndexes(ctx context.Context) error {
	_, err := r.media.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "owner_id", Value: 1}, {Key: "created_at", Value: -1}},
		Options: options.Index().SetName("idx_media_owner_created"),
	})
	if err != nil {
		return fmt.Errorf("ensure media owner index: %w", err)
	}
	return nil
}

// Insert stores media metadata. Binary content is not stored in MongoDB.
func (r *Repository) Insert(ctx context.Context, media *model.Media) error {
	result, err := r.media.InsertOne(ctx, media)
	if err != nil {
		return fmt.Errorf("insert media metadata: %w", err)
	}
	if oid, ok := result.InsertedID.(bson.ObjectID); ok {
		media.ID = oid
	}
	return nil
}

// FindByID returns media metadata by ID, or nil when missing.
func (r *Repository) FindByID(ctx context.Context, id bson.ObjectID) (*model.Media, error) {
	var media model.Media
	err := r.media.FindOne(ctx, bson.M{"_id": id}).Decode(&media)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find media: %w", err)
	}
	return &media, nil
}
