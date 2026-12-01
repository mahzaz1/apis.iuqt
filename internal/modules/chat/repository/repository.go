package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"apis.iuqt/internal/modules/chat/model"
	friendsrepo "apis.iuqt/internal/modules/friends/repository"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const (
	conversationsCollection = "conversations"
	messagesCollection      = "messages"
)

var (
	// ErrNotFriends is returned when non-friends attempt to open a private conversation.
	ErrNotFriends = errors.New("users are not friends")
	// ErrSameUser is returned when both participant IDs are the same.
	ErrSameUser = errors.New("conversation requires two distinct users")
	// ErrConversationNotFound is returned when a conversation document is missing.
	ErrConversationNotFound = errors.New("conversation not found")
)

// FriendshipChecker reports whether two users are friends.
type FriendshipChecker interface {
	AreFriends(ctx context.Context, userA, userB bson.ObjectID) (bool, error)
	FriendIDsAmong(ctx context.Context, userID bson.ObjectID, otherIDs []bson.ObjectID) (map[string]bool, error)
}

// Repository provides MongoDB access for conversation and message data.
type Repository struct {
	conversations *mongo.Collection
	messages      *mongo.Collection
	friends       FriendshipChecker
}

// New creates a chat repository bound to the given database.
// friends may be a *friendsrepo.Repository (or any FriendshipChecker).
func New(db *mongo.Database, friends FriendshipChecker) *Repository {
	return &Repository{
		conversations: db.Collection(conversationsCollection),
		messages:      db.Collection(messagesCollection),
		friends:       friends,
	}
}

// EnsureIndexes creates indexes required for conversations and messages.
func (r *Repository) EnsureIndexes(ctx context.Context) error {
	_, err := r.conversations.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "participant_low", Value: 1},
			{Key: "participant_high", Value: 1},
		},
		Options: options.Index().
			SetUnique(true).
			SetName("uniq_private_participant_pair").
			SetPartialFilterExpression(bson.M{"type": model.ConversationTypePrivate}),
	})
	if err != nil {
		return fmt.Errorf("ensure conversations private pair unique index: %w", err)
	}

	_, err = r.conversations.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "participants", Value: 1},
			{Key: "last_message_at", Value: -1},
		},
		Options: options.Index().SetName("idx_conversations_participants_last_message"),
	})
	if err != nil {
		return fmt.Errorf("ensure conversations participants index: %w", err)
	}

	_, err = r.conversations.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "participants", Value: 1},
			{Key: "updated_at", Value: -1},
		},
		Options: options.Index().SetName("idx_conversations_participants_updated"),
	})
	if err != nil {
		return fmt.Errorf("ensure conversations participants updated index: %w", err)
	}

	_, err = r.conversations.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "participants", Value: 1},
			{Key: "type", Value: 1},
			{Key: "last_message_at", Value: -1},
			{Key: "updated_at", Value: -1},
			{Key: "created_at", Value: -1},
			{Key: "_id", Value: -1},
		},
		Options: options.Index().SetName("idx_conversations_user_private_activity"),
	})
	if err != nil {
		return fmt.Errorf("ensure conversations user private activity index: %w", err)
	}

	_, err = r.messages.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "conversation_id", Value: 1},
			{Key: "created_at", Value: -1},
		},
		Options: options.Index().SetName("idx_messages_conversation_created"),
	})
	if err != nil {
		return fmt.Errorf("ensure messages conversation created index: %w", err)
	}

	_, err = r.messages.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "conversation_id", Value: 1},
			{Key: "created_at", Value: 1},
			{Key: "_id", Value: 1},
		},
		Options: options.Index().SetName("idx_messages_conversation_created_id_asc"),
	})
	if err != nil {
		return fmt.Errorf("ensure messages conversation history cursor index: %w", err)
	}

	_, err = r.messages.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "receiver_id", Value: 1},
			{Key: "status", Value: 1},
			{Key: "created_at", Value: -1},
		},
		Options: options.Index().SetName("idx_messages_receiver_status_created"),
	})
	if err != nil {
		return fmt.Errorf("ensure messages receiver status index: %w", err)
	}

	_, err = r.messages.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "conversation_id", Value: 1},
			{Key: "receiver_id", Value: 1},
			{Key: "status", Value: 1},
		},
		Options: options.Index().SetName("idx_messages_conversation_receiver_status"),
	})
	if err != nil {
		return fmt.Errorf("ensure messages conversation receiver status index: %w", err)
	}

	_, err = r.messages.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "media_id", Value: 1}},
		Options: options.Index().
			SetName("idx_messages_media_id").
			SetPartialFilterExpression(bson.M{"media_id": bson.M{"$exists": true}}),
	})
	if err != nil {
		return fmt.Errorf("ensure messages media_id index: %w", err)
	}

	return nil
}

// FindPrivateByParticipants returns the private conversation for the user pair, if any.
func (r *Repository) FindPrivateByParticipants(ctx context.Context, userA, userB bson.ObjectID) (*model.Conversation, error) {
	if userA == userB {
		return nil, ErrSameUser
	}
	low, high := model.OrderedUserPair(userA, userB)
	var conv model.Conversation
	err := r.conversations.FindOne(ctx, bson.M{
		"type":             model.ConversationTypePrivate,
		"participant_low":  low,
		"participant_high": high,
	}).Decode(&conv)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find private conversation: %w", err)
	}
	return &conv, nil
}

// CreatePrivateConversation creates a private conversation between two friends.
// If a conversation for the pair already exists (including concurrent inserts),
// the existing document is returned with created=false instead of failing.
func (r *Repository) CreatePrivateConversation(ctx context.Context, userA, userB bson.ObjectID) (*model.Conversation, bool, error) {
	if userA == userB {
		return nil, false, ErrSameUser
	}

	ok, err := r.friends.AreFriends(ctx, userA, userB)
	if err != nil {
		return nil, false, fmt.Errorf("check friendship: %w", err)
	}
	if !ok {
		return nil, false, ErrNotFriends
	}

	if existing, err := r.FindPrivateByParticipants(ctx, userA, userB); err != nil {
		return nil, false, err
	} else if existing != nil {
		return existing, false, nil
	}

	low, high := model.OrderedUserPair(userA, userB)
	now := time.Now().UTC()
	conv := &model.Conversation{
		Type:            model.ConversationTypePrivate,
		Participants:    []bson.ObjectID{low, high},
		ParticipantLow:  low,
		ParticipantHigh: high,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	result, err := r.conversations.InsertOne(ctx, conv)
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			existing, findErr := r.FindPrivateByParticipants(ctx, userA, userB)
			if findErr != nil {
				return nil, false, findErr
			}
			if existing == nil {
				return nil, false, fmt.Errorf("private conversation missing after duplicate key")
			}
			return existing, false, nil
		}
		return nil, false, fmt.Errorf("insert private conversation: %w", err)
	}
	if oid, ok := result.InsertedID.(bson.ObjectID); ok {
		conv.ID = oid
	}
	return conv, true, nil
}

// AreFriends reports whether the two users are currently friends.
func (r *Repository) AreFriends(ctx context.Context, userA, userB bson.ObjectID) (bool, error) {
	return r.friends.AreFriends(ctx, userA, userB)
}

// FriendIDsAmong returns which of otherIDs are currently friends with userID.
func (r *Repository) FriendIDsAmong(ctx context.Context, userID bson.ObjectID, otherIDs []bson.ObjectID) (map[string]bool, error) {
	return r.friends.FriendIDsAmong(ctx, userID, otherIDs)
}

// FindConversationByID returns a conversation by ID.
func (r *Repository) FindConversationByID(ctx context.Context, id bson.ObjectID) (*model.Conversation, error) {
	var conv model.Conversation
	err := r.conversations.FindOne(ctx, bson.M{"_id": id}).Decode(&conv)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find conversation by id: %w", err)
	}
	return &conv, nil
}

// ListConversationsByUser returns private conversations involving the user, newest activity first.
// Sort is stable: last_message_at, then updated_at, created_at, and _id as tiebreakers.
func (r *Repository) ListConversationsByUser(ctx context.Context, userID bson.ObjectID, limit, offset int64) ([]model.Conversation, int64, error) {
	filter := bson.M{
		"participants": userID,
		"type":         model.ConversationTypePrivate,
	}

	total, err := r.conversations.CountDocuments(ctx, filter)
	if err != nil {
		return nil, 0, fmt.Errorf("count conversations: %w", err)
	}

	opts := options.Find().
		SetSort(bson.D{
			{Key: "last_message_at", Value: -1},
			{Key: "updated_at", Value: -1},
			{Key: "created_at", Value: -1},
			{Key: "_id", Value: -1},
		}).
		SetLimit(limit).
		SetSkip(offset)

	cursor, err := r.conversations.Find(ctx, filter, opts)
	if err != nil {
		return nil, 0, fmt.Errorf("list conversations: %w", err)
	}
	defer cursor.Close(ctx)

	var items []model.Conversation
	for cursor.Next(ctx) {
		var conv model.Conversation
		if err := cursor.Decode(&conv); err != nil {
			return nil, 0, fmt.Errorf("decode conversation: %w", err)
		}
		items = append(items, conv)
	}
	if err := cursor.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate conversations: %w", err)
	}
	if items == nil {
		items = []model.Conversation{}
	}
	return items, total, nil
}

// FindLatestMessagesByConversationIDs returns the newest message for each conversation ID.
func (r *Repository) FindLatestMessagesByConversationIDs(ctx context.Context, conversationIDs []bson.ObjectID) (map[string]*model.Message, error) {
	out := make(map[string]*model.Message, len(conversationIDs))
	if len(conversationIDs) == 0 {
		return out, nil
	}

	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: bson.M{"conversation_id": bson.M{"$in": conversationIDs}}}},
		{{Key: "$sort", Value: bson.D{{Key: "created_at", Value: -1}, {Key: "_id", Value: -1}}}},
		{{Key: "$group", Value: bson.M{
			"_id": "$conversation_id",
			"doc": bson.M{"$first": "$$ROOT"},
		}}},
	}

	cursor, err := r.messages.Aggregate(ctx, pipeline)
	if err != nil {
		return nil, fmt.Errorf("aggregate latest messages: %w", err)
	}
	defer cursor.Close(ctx)

	for cursor.Next(ctx) {
		var row struct {
			Doc model.Message `bson:"doc"`
		}
		if err := cursor.Decode(&row); err != nil {
			return nil, fmt.Errorf("decode latest message: %w", err)
		}
		msg := row.Doc
		out[msg.ConversationID.Hex()] = &msg
	}
	if err := cursor.Err(); err != nil {
		return nil, fmt.Errorf("iterate latest messages: %w", err)
	}
	return out, nil
}

// UpdateLastMessageAt sets last_message_at and updated_at on a conversation.
func (r *Repository) UpdateLastMessageAt(ctx context.Context, conversationID bson.ObjectID, at time.Time) error {
	at = at.UTC()
	result, err := r.conversations.UpdateOne(ctx, bson.M{"_id": conversationID}, bson.M{
		"$set": bson.M{
			"last_message_at": at,
			"updated_at":      at,
		},
	})
	if err != nil {
		return fmt.Errorf("update last_message_at: %w", err)
	}
	if result.MatchedCount == 0 {
		return ErrConversationNotFound
	}
	return nil
}

// SaveMessage inserts a message document.
func (r *Repository) SaveMessage(ctx context.Context, msg *model.Message) (*model.Message, error) {
	if msg == nil {
		return nil, fmt.Errorf("message is nil")
	}
	if msg.MessageType == "" {
		msg.MessageType = model.MessageTypeText
	}
	if msg.Status == "" {
		msg.Status = model.MessageStatusSent
	}
	now := time.Now().UTC()
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = now
	}
	msg.UpdatedAt = now

	result, err := r.messages.InsertOne(ctx, msg)
	if err != nil {
		return nil, fmt.Errorf("insert message: %w", err)
	}
	if oid, ok := result.InsertedID.(bson.ObjectID); ok {
		msg.ID = oid
	}
	return msg, nil
}

// ListMessagesByConversation returns messages for a conversation, newest first, with offset pagination.
func (r *Repository) ListMessagesByConversation(ctx context.Context, conversationID bson.ObjectID, limit, offset int64) ([]model.Message, int64, error) {
	filter := bson.M{"conversation_id": conversationID}

	total, err := r.messages.CountDocuments(ctx, filter)
	if err != nil {
		return nil, 0, fmt.Errorf("count messages: %w", err)
	}

	opts := options.Find().
		SetSort(bson.D{{Key: "created_at", Value: -1}}).
		SetLimit(limit).
		SetSkip(offset)

	cursor, err := r.messages.Find(ctx, filter, opts)
	if err != nil {
		return nil, 0, fmt.Errorf("list messages: %w", err)
	}
	defer cursor.Close(ctx)

	var items []model.Message
	for cursor.Next(ctx) {
		var msg model.Message
		if err := cursor.Decode(&msg); err != nil {
			return nil, 0, fmt.Errorf("decode message: %w", err)
		}
		items = append(items, msg)
	}
	if err := cursor.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate messages: %w", err)
	}
	if items == nil {
		items = []model.Message{}
	}
	return items, total, nil
}

// MessageCursor is a stable history pagination cursor based on created_at and _id.
type MessageCursor struct {
	CreatedAt time.Time
	ID        bson.ObjectID
}

// ListMessagesByConversationAfter returns messages after the optional cursor in chronological order.
// Callers should request limit+1 to detect whether another page exists.
func (r *Repository) ListMessagesByConversationAfter(
	ctx context.Context,
	conversationID bson.ObjectID,
	after *MessageCursor,
	limit int64,
) ([]model.Message, error) {
	filter := bson.M{"conversation_id": conversationID}
	if after != nil {
		filter["$or"] = []bson.M{
			{"created_at": bson.M{"$gt": after.CreatedAt}},
			{
				"created_at": after.CreatedAt,
				"_id":        bson.M{"$gt": after.ID},
			},
		}
	}

	opts := options.Find().
		SetSort(bson.D{
			{Key: "created_at", Value: 1},
			{Key: "_id", Value: 1},
		}).
		SetLimit(limit)

	cursor, err := r.messages.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("list messages after cursor: %w", err)
	}
	defer cursor.Close(ctx)

	var items []model.Message
	for cursor.Next(ctx) {
		var msg model.Message
		if err := cursor.Decode(&msg); err != nil {
			return nil, fmt.Errorf("decode message: %w", err)
		}
		items = append(items, msg)
	}
	if err := cursor.Err(); err != nil {
		return nil, fmt.Errorf("iterate messages after cursor: %w", err)
	}
	if items == nil {
		items = []model.Message{}
	}
	return items, nil
}

// CountUnreadByConversations returns unread message counts for the receiver,
// grouped by conversation ID. Unread means status != read and receiver_id matches.
func (r *Repository) CountUnreadByConversations(
	ctx context.Context,
	receiverID bson.ObjectID,
	conversationIDs []bson.ObjectID,
) (map[string]int64, error) {
	out := make(map[string]int64, len(conversationIDs))
	if len(conversationIDs) == 0 {
		return out, nil
	}

	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: bson.M{
			"receiver_id":     receiverID,
			"conversation_id": bson.M{"$in": conversationIDs},
			"status":          bson.M{"$ne": model.MessageStatusRead},
		}}},
		{{Key: "$group", Value: bson.M{
			"_id":   "$conversation_id",
			"count": bson.M{"$sum": 1},
		}}},
	}

	cursor, err := r.messages.Aggregate(ctx, pipeline)
	if err != nil {
		return nil, fmt.Errorf("aggregate unread by conversation: %w", err)
	}
	defer cursor.Close(ctx)

	for cursor.Next(ctx) {
		var row struct {
			ID    bson.ObjectID `bson:"_id"`
			Count int64         `bson:"count"`
		}
		if err := cursor.Decode(&row); err != nil {
			return nil, fmt.Errorf("decode unread count: %w", err)
		}
		out[row.ID.Hex()] = row.Count
	}
	if err := cursor.Err(); err != nil {
		return nil, fmt.Errorf("iterate unread counts: %w", err)
	}
	return out, nil
}

// CountUnreadTotal returns all unread messages received by the user.
func (r *Repository) CountUnreadTotal(ctx context.Context, receiverID bson.ObjectID) (int64, error) {
	total, err := r.messages.CountDocuments(ctx, bson.M{
		"receiver_id": receiverID,
		"status":      bson.M{"$ne": model.MessageStatusRead},
	})
	if err != nil {
		return 0, fmt.Errorf("count total unread: %w", err)
	}
	return total, nil
}

// CountUnreadInConversation returns unread messages for one conversation and receiver.
func (r *Repository) CountUnreadInConversation(
	ctx context.Context,
	receiverID, conversationID bson.ObjectID,
) (int64, error) {
	total, err := r.messages.CountDocuments(ctx, bson.M{
		"receiver_id":     receiverID,
		"conversation_id": conversationID,
		"status":          bson.M{"$ne": model.MessageStatusRead},
	})
	if err != nil {
		return 0, fmt.Errorf("count conversation unread: %w", err)
	}
	return total, nil
}

// FindMessagesByIDs returns messages for the given IDs. Missing IDs are omitted.
func (r *Repository) FindMessagesByIDs(ctx context.Context, ids []bson.ObjectID) ([]model.Message, error) {
	if len(ids) == 0 {
		return []model.Message{}, nil
	}
	cursor, err := r.messages.Find(ctx, bson.M{"_id": bson.M{"$in": ids}})
	if err != nil {
		return nil, fmt.Errorf("find messages by ids: %w", err)
	}
	defer cursor.Close(ctx)

	var items []model.Message
	for cursor.Next(ctx) {
		var msg model.Message
		if err := cursor.Decode(&msg); err != nil {
			return nil, fmt.Errorf("decode message: %w", err)
		}
		items = append(items, msg)
	}
	if err := cursor.Err(); err != nil {
		return nil, fmt.Errorf("iterate messages by ids: %w", err)
	}
	if items == nil {
		items = []model.Message{}
	}
	return items, nil
}

// MarkMessageDelivered conditionally upgrades a message from sent to delivered.
// Returns the updated message and whether a status transition occurred.
// Already delivered/read messages are left unchanged (no downgrade).
func (r *Repository) MarkMessageDelivered(ctx context.Context, messageID bson.ObjectID, deliveredAt time.Time) (*model.Message, bool, error) {
	deliveredAt = deliveredAt.UTC()
	opts := options.FindOneAndUpdate().SetReturnDocument(options.After)
	var updated model.Message
	err := r.messages.FindOneAndUpdate(ctx, bson.M{
		"_id":    messageID,
		"status": model.MessageStatusSent,
	}, bson.M{
		"$set": bson.M{
			"status":       model.MessageStatusDelivered,
			"delivered_at": deliveredAt,
			"updated_at":   deliveredAt,
		},
	}, opts).Decode(&updated)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("mark message delivered: %w", err)
	}
	return &updated, true, nil
}

// MarkMessagesRead conditionally upgrades eligible messages to read.
// Only messages matching conversationID + receiverID with status sent/delivered are updated.
// Returns the IDs that transitioned to read.
func (r *Repository) MarkMessagesRead(
	ctx context.Context,
	conversationID, receiverID bson.ObjectID,
	messageIDs []bson.ObjectID,
	readAt time.Time,
) ([]bson.ObjectID, error) {
	if len(messageIDs) == 0 {
		return []bson.ObjectID{}, nil
	}
	readAt = readAt.UTC()

	updatedIDs := make([]bson.ObjectID, 0, len(messageIDs))
	opts := options.FindOneAndUpdate().SetReturnDocument(options.After)
	for _, id := range messageIDs {
		var updated model.Message
		err := r.messages.FindOneAndUpdate(ctx, bson.M{
			"_id":             id,
			"conversation_id": conversationID,
			"receiver_id":     receiverID,
			"status": bson.M{
				"$in": []string{model.MessageStatusSent, model.MessageStatusDelivered},
			},
		}, bson.M{
			"$set": bson.M{
				"status":     model.MessageStatusRead,
				"read_at":    readAt,
				"updated_at": readAt,
			},
		}, opts).Decode(&updated)
		if errors.Is(err, mongo.ErrNoDocuments) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("mark message read: %w", err)
		}
		updatedIDs = append(updatedIDs, updated.ID)
	}
	return updatedIDs, nil
}

// HasSharedMediaMessage reports whether mediaID appears on a message where userID
// is the sender or receiver. Used for secure media retrieval authorization.
func (r *Repository) HasSharedMediaMessage(ctx context.Context, userID, mediaID bson.ObjectID) (bool, error) {
	err := r.messages.FindOne(ctx, bson.M{
		"media_id": mediaID,
		"$or": []bson.M{
			{"sender_id": userID},
			{"receiver_id": userID},
		},
	}).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("find shared media message: %w", err)
	}
	return true, nil
}

// Ensure friendsrepo is referenced so callers can pass *friendsrepo.Repository
// without an unused-import issue when only the interface is used in this file.
var _ FriendshipChecker = (*friendsrepo.Repository)(nil)
