package repository

import (
	"context"
	"fmt"
	"time"

	"apis.iuqt/internal/modules/chat/model"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// StarMessage upserts a personal star for the user on a message.
func (r *Repository) StarMessage(ctx context.Context, userID, conversationID, messageID bson.ObjectID, starredAt time.Time) (*model.StarredMessage, error) {
	if r == nil || r.starredMessages == nil {
		return nil, fmt.Errorf("starred messages store is not configured")
	}
	filter := bson.M{
		"user_id":    userID,
		"message_id": messageID,
	}
	update := bson.M{
		"$set": bson.M{
			"conversation_id": conversationID,
			"starred_at":      starredAt,
		},
		"$setOnInsert": bson.M{
			"user_id":    userID,
			"message_id": messageID,
		},
	}
	opts := options.FindOneAndUpdate().
		SetUpsert(true).
		SetReturnDocument(options.After)
	var out model.StarredMessage
	err := r.starredMessages.FindOneAndUpdate(ctx, filter, update, opts).Decode(&out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// UnstarMessage removes a personal star. Idempotent.
func (r *Repository) UnstarMessage(ctx context.Context, userID, messageID bson.ObjectID) (bool, error) {
	if r == nil || r.starredMessages == nil {
		return false, nil
	}
	res, err := r.starredMessages.DeleteOne(ctx, bson.M{
		"user_id":    userID,
		"message_id": messageID,
	})
	if err != nil {
		return false, err
	}
	return res.DeletedCount > 0, nil
}

// ListStarredMessageIDsAmong returns which of the given message IDs the user has starred.
func (r *Repository) ListStarredMessageIDsAmong(ctx context.Context, userID bson.ObjectID, messageIDs []bson.ObjectID) (map[string]bool, error) {
	out := map[string]bool{}
	if r == nil || r.starredMessages == nil || len(messageIDs) == 0 {
		return out, nil
	}
	cursor, err := r.starredMessages.Find(ctx, bson.M{
		"user_id":    userID,
		"message_id": bson.M{"$in": messageIDs},
	}, options.Find().SetProjection(bson.M{"message_id": 1}))
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	for cursor.Next(ctx) {
		var row struct {
			MessageID bson.ObjectID `bson:"message_id"`
		}
		if err := cursor.Decode(&row); err != nil {
			return nil, err
		}
		out[row.MessageID.Hex()] = true
	}
	return out, cursor.Err()
}

// ListStarredMessages returns the user's stars newest-first (optional conversation filter).
func (r *Repository) ListStarredMessages(ctx context.Context, userID bson.ObjectID, conversationID *bson.ObjectID, limit, offset int64) ([]model.StarredMessage, int64, error) {
	if r == nil || r.starredMessages == nil {
		return nil, 0, nil
	}
	filter := bson.M{"user_id": userID}
	if conversationID != nil && !conversationID.IsZero() {
		filter["conversation_id"] = *conversationID
	}
	total, err := r.starredMessages.CountDocuments(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	opts := options.Find().
		SetSort(bson.D{{Key: "starred_at", Value: -1}, {Key: "_id", Value: -1}}).
		SetSkip(offset).
		SetLimit(limit)
	cursor, err := r.starredMessages.Find(ctx, filter, opts)
	if err != nil {
		return nil, 0, err
	}
	defer cursor.Close(ctx)

	items := make([]model.StarredMessage, 0)
	for cursor.Next(ctx) {
		var row model.StarredMessage
		if err := cursor.Decode(&row); err != nil {
			return nil, 0, err
		}
		items = append(items, row)
	}
	return items, total, cursor.Err()
}

// DeleteStarsForUserMessages removes stars for specific messages for one user.
func (r *Repository) DeleteStarsForUserMessages(ctx context.Context, userID bson.ObjectID, messageIDs []bson.ObjectID) error {
	if r == nil || r.starredMessages == nil || len(messageIDs) == 0 {
		return nil
	}
	_, err := r.starredMessages.DeleteMany(ctx, bson.M{
		"user_id":    userID,
		"message_id": bson.M{"$in": messageIDs},
	})
	return err
}

// DeleteStarsForUserConversation removes all of a user's stars in one conversation.
func (r *Repository) DeleteStarsForUserConversation(ctx context.Context, userID, conversationID bson.ObjectID) error {
	if r == nil || r.starredMessages == nil {
		return nil
	}
	_, err := r.starredMessages.DeleteMany(ctx, bson.M{
		"user_id":         userID,
		"conversation_id": conversationID,
	})
	return err
}

// FindStarredMessage loads one star row for the user, or nil when missing.
func (r *Repository) FindStarredMessage(ctx context.Context, userID, messageID bson.ObjectID) (*model.StarredMessage, error) {
	if r == nil || r.starredMessages == nil {
		return nil, nil
	}
	var out model.StarredMessage
	err := r.starredMessages.FindOne(ctx, bson.M{
		"user_id":    userID,
		"message_id": messageID,
	}).Decode(&out)
	if err != nil {
		if err == mongo.ErrNoDocuments {
			return nil, nil
		}
		return nil, err
	}
	return &out, nil
}
