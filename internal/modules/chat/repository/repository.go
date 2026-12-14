package repository

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"apis.iuqt/internal/modules/chat/model"
	friendsrepo "apis.iuqt/internal/modules/friends/repository"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const (
	conversationsCollection          = "conversations"
	messagesCollection               = "messages"
	messageReceiptsCollection        = "message_receipts"
	conversationUserStatesCollection = "conversation_user_states"
)

var (
	// ErrNotFriends is returned when non-friends attempt to open a private conversation.
	ErrNotFriends = errors.New("users are not friends")
	// ErrSameUser is returned when both participant IDs are the same.
	ErrSameUser = errors.New("conversation requires two distinct users")
	// ErrConversationNotFound is returned when a conversation document is missing.
	ErrConversationNotFound = errors.New("conversation not found")
)

// FriendshipChecker reports whether two users are friends or blocked.
type FriendshipChecker interface {
	AreFriends(ctx context.Context, userA, userB bson.ObjectID) (bool, error)
	FriendIDsAmong(ctx context.Context, userID bson.ObjectID, otherIDs []bson.ObjectID) (map[string]bool, error)
	IsBlockedEitherWay(ctx context.Context, userA, userB bson.ObjectID) (bool, error)
}

// Repository provides MongoDB access for conversation and message data.
type Repository struct {
	conversations          *mongo.Collection
	messages               *mongo.Collection
	messageReceipts        *mongo.Collection
	conversationUserStates *mongo.Collection
	friends                FriendshipChecker
}

// New creates a chat repository bound to the given database.
// friends may be a *friendsrepo.Repository (or any FriendshipChecker).
func New(db *mongo.Database, friends FriendshipChecker) *Repository {
	return &Repository{
		conversations:          db.Collection(conversationsCollection),
		messages:               db.Collection(messagesCollection),
		messageReceipts:        db.Collection(messageReceiptsCollection),
		conversationUserStates: db.Collection(conversationUserStatesCollection),
		friends:                friends,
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

	_, err = r.conversations.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "type", Value: 1},
			{Key: "active", Value: 1},
			{Key: "participants", Value: 1},
			{Key: "last_message_at", Value: -1},
		},
		Options: options.Index().SetName("idx_conversations_group_active_participants"),
	})
	if err != nil {
		return fmt.Errorf("ensure conversations group active participants index: %w", err)
	}

	_, err = r.messageReceipts.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "message_id", Value: 1},
			{Key: "user_id", Value: 1},
		},
		Options: options.Index().
			SetUnique(true).
			SetName("uniq_message_receipt_user"),
	})
	if err != nil {
		return fmt.Errorf("ensure message receipts unique index: %w", err)
	}

	_, err = r.messageReceipts.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "conversation_id", Value: 1},
			{Key: "user_id", Value: 1},
			{Key: "status", Value: 1},
		},
		Options: options.Index().SetName("idx_receipts_conversation_user_status"),
	})
	if err != nil {
		return fmt.Errorf("ensure message receipts conversation user status index: %w", err)
	}

	_, err = r.messageReceipts.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "user_id", Value: 1},
			{Key: "status", Value: 1},
			{Key: "created_at", Value: -1},
		},
		Options: options.Index().SetName("idx_receipts_user_status_created"),
	})
	if err != nil {
		return fmt.Errorf("ensure message receipts user status created index: %w", err)
	}

	_, err = r.conversationUserStates.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "user_id", Value: 1},
			{Key: "conversation_id", Value: 1},
		},
		Options: options.Index().
			SetUnique(true).
			SetName("uniq_conversation_user_state"),
	})
	if err != nil {
		return fmt.Errorf("ensure conversation user state unique index: %w", err)
	}

	_, err = r.conversationUserStates.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "user_id", Value: 1},
			{Key: "archived", Value: 1},
			{Key: "archived_at", Value: -1},
		},
		Options: options.Index().
			SetName("idx_conversation_user_archived").
			SetPartialFilterExpression(bson.M{"archived": true}),
	})
	if err != nil {
		return fmt.Errorf("ensure conversation user archived index: %w", err)
	}

	_, err = r.conversationUserStates.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "user_id", Value: 1},
			{Key: "pinned", Value: 1},
			{Key: "pinned_at", Value: -1},
		},
		Options: options.Index().
			SetName("idx_conversation_user_pinned").
			SetPartialFilterExpression(bson.M{"pinned": true}),
	})
	if err != nil {
		return fmt.Errorf("ensure conversation user pinned index: %w", err)
	}

	return nil
}

// ListCoParticipantIDs returns other users who share a private chat or group
// with userID, including people who left a group but still share its history.
func (r *Repository) ListCoParticipantIDs(ctx context.Context, userID bson.ObjectID) ([]bson.ObjectID, error) {
	cursor, err := r.conversations.Find(ctx, bson.M{
		"participants": userID,
	}, options.Find().SetProjection(bson.M{"participants": 1}))
	if err != nil {
		return nil, fmt.Errorf("list co-participants: %w", err)
	}
	defer cursor.Close(ctx)

	seen := map[string]bson.ObjectID{}
	for cursor.Next(ctx) {
		var row struct {
			Participants []bson.ObjectID `bson:"participants"`
		}
		if err := cursor.Decode(&row); err != nil {
			return nil, fmt.Errorf("decode co-participants: %w", err)
		}
		for _, id := range row.Participants {
			if id == userID || id.IsZero() {
				continue
			}
			seen[id.Hex()] = id
		}
	}
	if err := cursor.Err(); err != nil {
		return nil, fmt.Errorf("iterate co-participants: %w", err)
	}

	out := make([]bson.ObjectID, 0, len(seen))
	for _, id := range seen {
		out = append(out, id)
	}
	return out, nil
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

	blocked, err := r.friends.IsBlockedEitherWay(ctx, userA, userB)
	if err != nil {
		return nil, false, fmt.Errorf("check block: %w", err)
	}
	if blocked {
		return nil, false, ErrNotFriends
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

// AreFriends reports whether the two users are currently friends and not blocked either way.
func (r *Repository) AreFriends(ctx context.Context, userA, userB bson.ObjectID) (bool, error) {
	blocked, err := r.friends.IsBlockedEitherWay(ctx, userA, userB)
	if err != nil {
		return false, err
	}
	if blocked {
		return false, nil
	}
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

// ListedConversation is a conversation row for inbox APIs, with per-user pin state.
type ListedConversation struct {
	Conversation model.Conversation
	Pinned       bool
}

// ListConversationsByUser returns private and group conversations for the user,
// including groups the user left/was removed from (same visibility pattern as
// unfriended private chats).
//
// When archivedOnly is false, conversations this user archived are excluded and
// results are sorted: pinned first (newest pin first), then by last activity.
// When archivedOnly is true, only archived conversations are returned (activity sort).
//
// Group visibility matches any of:
//   - participants contains user (soft-leave keeps this)
//   - members.user_id contains user (including left_at set)
//   - user sent messages or has receipts in that group (repairs pre-soft-leave hard removes)
func (r *Repository) ListConversationsByUser(ctx context.Context, userID bson.ObjectID, limit, offset int64, archivedOnly bool) ([]ListedConversation, int64, error) {
	touchedGroupIDs, err := r.findGroupIDsTouchedByUser(ctx, userID)
	if err != nil {
		return nil, 0, err
	}

	archivedIDs, err := r.ListArchivedConversationIDs(ctx, userID)
	if err != nil {
		return nil, 0, err
	}
	if archivedOnly && len(archivedIDs) == 0 {
		return []ListedConversation{}, 0, nil
	}

	filter := bson.M{
		"$and": []bson.M{
			{
				"$or": []bson.M{
					{
						"type":         model.ConversationTypePrivate,
						"participants": userID,
					},
					{
						"type":         model.ConversationTypeGroup,
						"participants": userID,
					},
					{
						"type":            model.ConversationTypeGroup,
						"members.user_id": userID,
					},
					{
						"type": model.ConversationTypeGroup,
						"_id":  bson.M{"$in": touchedGroupIDs},
					},
				},
			},
			// Delete-chat-for-me: omit conversations the viewer hid until a new message un-hides them.
			{"hidden_for": bson.M{"$nin": []bson.ObjectID{userID}}},
		},
	}
	if archivedOnly {
		filter["_id"] = bson.M{"$in": archivedIDs}
	} else if len(archivedIDs) > 0 {
		filter["_id"] = bson.M{"$nin": archivedIDs}
	}

	total, err := r.conversations.CountDocuments(ctx, filter)
	if err != nil {
		return nil, 0, fmt.Errorf("count conversations: %w", err)
	}

	sortStage := bson.D{
		{Key: "last_message_at", Value: -1},
		{Key: "updated_at", Value: -1},
		{Key: "created_at", Value: -1},
		{Key: "_id", Value: -1},
	}
	if !archivedOnly {
		sortStage = bson.D{
			{Key: "pinned", Value: -1},
			{Key: "pinned_at", Value: -1},
			{Key: "last_message_at", Value: -1},
			{Key: "updated_at", Value: -1},
			{Key: "created_at", Value: -1},
			{Key: "_id", Value: -1},
		}
	}

	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: filter}},
		{{Key: "$lookup", Value: bson.M{
			"from": conversationUserStatesCollection,
			"let":  bson.M{"cid": "$_id"},
			"pipeline": mongo.Pipeline{
				{{Key: "$match", Value: bson.M{
					"$expr": bson.M{"$and": bson.A{
						bson.M{"$eq": bson.A{"$conversation_id", "$$cid"}},
						bson.M{"$eq": bson.A{"$user_id", userID}},
					}},
				}}},
				{{Key: "$project", Value: bson.M{"pinned": 1, "pinned_at": 1}}},
			},
			"as": "user_state",
		}}},
		{{Key: "$addFields", Value: bson.M{
			"pinned": bson.M{"$ifNull": bson.A{
				bson.M{"$arrayElemAt": bson.A{"$user_state.pinned", 0}},
				false,
			}},
			"pinned_at": bson.M{"$arrayElemAt": bson.A{"$user_state.pinned_at", 0}},
		}}},
		{{Key: "$project", Value: bson.M{"user_state": 0}}},
		{{Key: "$sort", Value: sortStage}},
		{{Key: "$skip", Value: offset}},
		{{Key: "$limit", Value: limit}},
	}

	cursor, err := r.conversations.Aggregate(ctx, pipeline)
	if err != nil {
		return nil, 0, fmt.Errorf("list conversations: %w", err)
	}
	defer cursor.Close(ctx)

	type row struct {
		model.Conversation `bson:",inline"`
		Pinned             bool `bson:"pinned"`
	}
	items := make([]ListedConversation, 0)
	for cursor.Next(ctx) {
		var doc row
		if err := cursor.Decode(&doc); err != nil {
			return nil, 0, fmt.Errorf("decode conversation: %w", err)
		}
		items = append(items, ListedConversation{
			Conversation: doc.Conversation,
			Pinned:       doc.Pinned,
		})
	}
	if err := cursor.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate conversations: %w", err)
	}
	return items, total, nil
}

// findGroupIDsTouchedByUser returns group conversation IDs the user sent to or
// received receipts for. Used to keep hard-removed former members' threads visible.
func (r *Repository) findGroupIDsTouchedByUser(ctx context.Context, userID bson.ObjectID) ([]bson.ObjectID, error) {
	seen := map[string]bson.ObjectID{}

	msgCur, err := r.messages.Find(ctx, bson.M{"sender_id": userID}, options.Find().
		SetProjection(bson.M{"conversation_id": 1}))
	if err != nil {
		return nil, fmt.Errorf("find messages for group access: %w", err)
	}
	defer msgCur.Close(ctx)
	for msgCur.Next(ctx) {
		var row struct {
			ConversationID bson.ObjectID `bson:"conversation_id"`
		}
		if err := msgCur.Decode(&row); err != nil {
			return nil, fmt.Errorf("decode message conversation id: %w", err)
		}
		seen[row.ConversationID.Hex()] = row.ConversationID
	}
	if err := msgCur.Err(); err != nil {
		return nil, fmt.Errorf("iterate message conversation ids: %w", err)
	}

	rcptCur, err := r.messageReceipts.Find(ctx, bson.M{"user_id": userID}, options.Find().
		SetProjection(bson.M{"conversation_id": 1}))
	if err != nil {
		return nil, fmt.Errorf("find receipts for group access: %w", err)
	}
	defer rcptCur.Close(ctx)
	for rcptCur.Next(ctx) {
		var row struct {
			ConversationID bson.ObjectID `bson:"conversation_id"`
		}
		if err := rcptCur.Decode(&row); err != nil {
			return nil, fmt.Errorf("decode receipt conversation id: %w", err)
		}
		seen[row.ConversationID.Hex()] = row.ConversationID
	}
	if err := rcptCur.Err(); err != nil {
		return nil, fmt.Errorf("iterate receipt conversation ids: %w", err)
	}

	out := make([]bson.ObjectID, 0, len(seen))
	for _, id := range seen {
		out = append(out, id)
	}
	return out, nil
}

// UserTouchedGroup reports whether the user sent a message or has a receipt in the group.
func (r *Repository) UserTouchedGroup(ctx context.Context, userID, conversationID bson.ObjectID) (bool, error) {
	err := r.messages.FindOne(ctx, bson.M{
		"conversation_id": conversationID,
		"sender_id":       userID,
	}).Err()
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, mongo.ErrNoDocuments) {
		return false, fmt.Errorf("find group message by sender: %w", err)
	}

	err = r.messageReceipts.FindOne(ctx, bson.M{
		"conversation_id": conversationID,
		"user_id":         userID,
	}).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("find group receipt by user: %w", err)
	}
	return true, nil
}

// EnsureSoftLeftGroupMember restores a former member onto participants/members with left_at set.
// Idempotent when the user is already present.
func (r *Repository) EnsureSoftLeftGroupMember(ctx context.Context, conversationID, userID bson.ObjectID) (*model.Conversation, error) {
	conv, err := r.FindConversationByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if conv == nil || conv.Type != model.ConversationTypeGroup {
		return nil, ErrConversationNotFound
	}
	if conv.IsActiveMember(userID) {
		return conv, nil
	}

	now := time.Now().UTC()
	participants := append([]bson.ObjectID{}, conv.Participants...)
	if !containsObjectID(participants, userID) {
		participants = append(participants, userID)
	}

	members := append([]model.GroupMember{}, conv.Members...)
	found := false
	for i := range members {
		if members[i].UserID == userID {
			if members[i].LeftAt == nil {
				ts := now
				members[i].LeftAt = &ts
			}
			found = true
			break
		}
	}
	if !found {
		ts := now
		members = append(members, model.GroupMember{
			UserID:   userID,
			Role:     model.GroupRoleMember,
			JoinedAt: now,
			LeftAt:   &ts,
		})
	}

	active := conv.IsActive()
	return r.ReplaceGroupMembership(ctx, conversationID, participants, members, active)
}

func containsObjectID(ids []bson.ObjectID, target bson.ObjectID) bool {
	for _, id := range ids {
		if id == target {
			return true
		}
	}
	return false
}

// FindLatestMessagesByConversationIDs returns the newest visible message for each conversation
// from viewerID's perspective (skips messages the viewer deleted for themselves).
func (r *Repository) FindLatestMessagesByConversationIDs(ctx context.Context, conversationIDs []bson.ObjectID, viewerID bson.ObjectID) (map[string]*model.Message, error) {
	out := make(map[string]*model.Message, len(conversationIDs))
	if len(conversationIDs) == 0 {
		return out, nil
	}

	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: bson.M{
			"conversation_id": bson.M{"$in": conversationIDs},
			"deleted_for":     bson.M{"$nin": []bson.ObjectID{viewerID}},
		}}},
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
// Messages the viewer deleted for themselves are omitted. Callers should request limit+1 to detect
// whether another page exists.
func (r *Repository) ListMessagesByConversationAfter(
	ctx context.Context,
	conversationID bson.ObjectID,
	viewerID bson.ObjectID,
	after *MessageCursor,
	limit int64,
) ([]model.Message, error) {
	filter := bson.M{
		"conversation_id": conversationID,
		"deleted_for":     bson.M{"$nin": []bson.ObjectID{viewerID}},
	}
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

	items, err := decodeMessageCursorResults(ctx, cursor)
	if err != nil {
		return nil, err
	}
	return items, nil
}

// ListMessagesByConversationBefore returns up to limit messages strictly before the optional
// cursor, in chronological (ASC) order. A nil before cursor means the newest page.
// Callers should request limit+1 to detect whether another older page exists.
func (r *Repository) ListMessagesByConversationBefore(
	ctx context.Context,
	conversationID bson.ObjectID,
	viewerID bson.ObjectID,
	before *MessageCursor,
	limit int64,
) ([]model.Message, error) {
	filter := bson.M{
		"conversation_id": conversationID,
		"deleted_for":     bson.M{"$nin": []bson.ObjectID{viewerID}},
	}
	if before != nil {
		filter["$or"] = []bson.M{
			{"created_at": bson.M{"$lt": before.CreatedAt}},
			{
				"created_at": before.CreatedAt,
				"_id":        bson.M{"$lt": before.ID},
			},
		}
	}

	opts := options.Find().
		SetSort(bson.D{
			{Key: "created_at", Value: -1},
			{Key: "_id", Value: -1},
		}).
		SetLimit(limit)

	cursor, err := r.messages.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("list messages before cursor: %w", err)
	}
	defer cursor.Close(ctx)

	items, err := decodeMessageCursorResults(ctx, cursor)
	if err != nil {
		return nil, err
	}
	// Fetched newest-first; reverse to chronological ASC for callers.
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}
	return items, nil
}

func decodeMessageCursorResults(ctx context.Context, cursor *mongo.Cursor) ([]model.Message, error) {
	var items []model.Message
	for cursor.Next(ctx) {
		var msg model.Message
		if err := cursor.Decode(&msg); err != nil {
			return nil, fmt.Errorf("decode message: %w", err)
		}
		items = append(items, msg)
	}
	if err := cursor.Err(); err != nil {
		return nil, fmt.Errorf("iterate messages: %w", err)
	}
	if items == nil {
		items = []model.Message{}
	}
	return items, nil
}

// SearchMessagesInConversation returns text messages whose content contains query,
// newest first. Messages the viewer deleted for themselves are omitted.
// before is an exclusive cursor for paging to older matches (created_at/_id less than).
// Callers should request limit+1 to detect whether another page exists.
func (r *Repository) SearchMessagesInConversation(
	ctx context.Context,
	conversationID bson.ObjectID,
	viewerID bson.ObjectID,
	query string,
	before *MessageCursor,
	limit int64,
) ([]model.Message, error) {
	escaped := regexp.QuoteMeta(query)
	filter := bson.M{
		"conversation_id":         conversationID,
		"deleted_for":             bson.M{"$nin": []bson.ObjectID{viewerID}},
		"deleted_for_everyone_at": bson.M{"$exists": false},
		"message_type":            model.MessageTypeText,
		"content": bson.M{
			"$regex":   escaped,
			"$options": "i",
		},
	}
	if before != nil {
		filter["$or"] = []bson.M{
			{"created_at": bson.M{"$lt": before.CreatedAt}},
			{
				"created_at": before.CreatedAt,
				"_id":        bson.M{"$lt": before.ID},
			},
		}
	}

	opts := options.Find().
		SetSort(bson.D{
			{Key: "created_at", Value: -1},
			{Key: "_id", Value: -1},
		}).
		SetLimit(limit)

	cursor, err := r.messages.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("search messages: %w", err)
	}
	defer cursor.Close(ctx)

	var items []model.Message
	for cursor.Next(ctx) {
		var msg model.Message
		if err := cursor.Decode(&msg); err != nil {
			return nil, fmt.Errorf("decode search message: %w", err)
		}
		items = append(items, msg)
	}
	if err := cursor.Err(); err != nil {
		return nil, fmt.Errorf("iterate search messages: %w", err)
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
			"deleted_for":     bson.M{"$nin": []bson.ObjectID{receiverID}},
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
		"deleted_for": bson.M{"$nin": []bson.ObjectID{receiverID}},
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
		"deleted_for":     bson.M{"$nin": []bson.ObjectID{receiverID}},
	})
	if err != nil {
		return 0, fmt.Errorf("count conversation unread: %w", err)
	}
	return total, nil
}

// MarkMessagesDeletedForUser adds userID to deleted_for on the given messages (delete for me).
// Messages must already belong to conversationID; callers validate existence first.
func (r *Repository) MarkMessagesDeletedForUser(
	ctx context.Context,
	conversationID, userID bson.ObjectID,
	messageIDs []bson.ObjectID,
	deletedAt time.Time,
) error {
	if len(messageIDs) == 0 {
		return nil
	}
	deletedAt = deletedAt.UTC()
	_, err := r.messages.UpdateMany(ctx, bson.M{
		"_id":             bson.M{"$in": messageIDs},
		"conversation_id": conversationID,
	}, bson.M{
		"$addToSet": bson.M{"deleted_for": userID},
		"$set":      bson.M{"updated_at": deletedAt},
	})
	if err != nil {
		return fmt.Errorf("mark messages deleted for user: %w", err)
	}
	return nil
}

// ErrMessageNotFound is returned when a message mutation target cannot be updated.
var ErrMessageNotFound = errors.New("message not found")

// UpdateMessageContent sets a new text body on the sender's own message and stamps edited_at.
// Returns ErrMessageNotFound when the message is missing, not owned, not text, or deleted for everyone.
func (r *Repository) UpdateMessageContent(
	ctx context.Context,
	conversationID, messageID, senderID bson.ObjectID,
	content string,
	editedAt time.Time,
) (*model.Message, error) {
	editedAt = editedAt.UTC()
	opts := options.FindOneAndUpdate().SetReturnDocument(options.After)
	var updated model.Message
	// Enforce the same 5-minute window at write time to close races with the service check.
	err := r.messages.FindOneAndUpdate(ctx, bson.M{
		"_id":                     messageID,
		"conversation_id":         conversationID,
		"sender_id":               senderID,
		"message_type":            model.MessageTypeText,
		"deleted_for_everyone_at": bson.M{"$exists": false},
		"created_at":              bson.M{"$gte": editedAt.Add(-5 * time.Minute)},
	}, bson.M{
		"$set": bson.M{
			"content":    content,
			"edited_at":  editedAt,
			"updated_at": editedAt,
		},
	}, opts).Decode(&updated)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrMessageNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("update message content: %w", err)
	}
	return &updated, nil
}

// MarkMessagesDeletedForEveryone tombstones the sender's messages for all participants.
// Clears content/media so previews and media ACL cannot leak the original body.
// Only documents with matching sender_id are updated (caller must validate ownership).
func (r *Repository) MarkMessagesDeletedForEveryone(
	ctx context.Context,
	conversationID, senderID bson.ObjectID,
	messageIDs []bson.ObjectID,
	deletedAt time.Time,
) error {
	if len(messageIDs) == 0 {
		return nil
	}
	deletedAt = deletedAt.UTC()
	_, err := r.messages.UpdateMany(ctx, bson.M{
		"_id":             bson.M{"$in": messageIDs},
		"conversation_id": conversationID,
		"sender_id":       senderID,
	}, bson.M{
		"$set": bson.M{
			"content":                 "",
			"deleted_for_everyone_at": deletedAt,
			"updated_at":              deletedAt,
		},
		"$unset": bson.M{
			"media_id":         "",
			"duration_seconds": "",
		},
	})
	if err != nil {
		return fmt.Errorf("mark messages deleted for everyone: %w", err)
	}
	return nil
}

// MarkAllMessagesDeletedForUser hides every message in a conversation for one user.
func (r *Repository) MarkAllMessagesDeletedForUser(
	ctx context.Context,
	conversationID, userID bson.ObjectID,
	deletedAt time.Time,
) error {
	deletedAt = deletedAt.UTC()
	_, err := r.messages.UpdateMany(ctx, bson.M{
		"conversation_id": conversationID,
	}, bson.M{
		"$addToSet": bson.M{"deleted_for": userID},
		"$set":      bson.M{"updated_at": deletedAt},
	})
	if err != nil {
		return fmt.Errorf("mark all messages deleted for user: %w", err)
	}
	return nil
}

// HideConversationForUser marks a conversation hidden in the caller's inbox only.
func (r *Repository) HideConversationForUser(ctx context.Context, conversationID, userID bson.ObjectID) error {
	result, err := r.conversations.UpdateOne(ctx, bson.M{"_id": conversationID}, bson.M{
		"$addToSet": bson.M{"hidden_for": userID},
		"$set":      bson.M{"updated_at": time.Now().UTC()},
	})
	if err != nil {
		return fmt.Errorf("hide conversation for user: %w", err)
	}
	if result.MatchedCount == 0 {
		return ErrConversationNotFound
	}
	return nil
}

// ClearConversationHiddenForUsers removes hide flags so chats can reappear in those users' inboxes.
func (r *Repository) ClearConversationHiddenForUsers(ctx context.Context, conversationID bson.ObjectID, userIDs []bson.ObjectID) error {
	if len(userIDs) == 0 {
		return nil
	}
	_, err := r.conversations.UpdateOne(ctx, bson.M{"_id": conversationID}, bson.M{
		"$pull": bson.M{"hidden_for": bson.M{"$in": userIDs}},
		"$set":  bson.M{"updated_at": time.Now().UTC()},
	})
	if err != nil {
		return fmt.Errorf("clear conversation hidden for users: %w", err)
	}
	return nil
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

// HasSharedMediaMessage reports whether mediaID appears on a message the user may access:
// private sender/receiver, or a message in a conversation where the user is an active participant.
func (r *Repository) HasSharedMediaMessage(ctx context.Context, userID, mediaID bson.ObjectID) (bool, error) {
	notDeletedForEveryone := bson.M{"deleted_for_everyone_at": bson.M{"$exists": false}}
	err := r.messages.FindOne(ctx, bson.M{
		"media_id": mediaID,
		"$and": []bson.M{
			notDeletedForEveryone,
			{"$or": []bson.M{
				{"sender_id": userID},
				{"receiver_id": userID},
			}},
		},
	}).Err()
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, mongo.ErrNoDocuments) {
		return false, fmt.Errorf("find shared media message: %w", err)
	}

	// Group path: media on a message whose conversation currently includes the user.
	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: bson.M{
			"media_id":                mediaID,
			"deleted_for_everyone_at": bson.M{"$exists": false},
		}}},
		{{Key: "$lookup", Value: bson.M{
			"from":         conversationsCollection,
			"localField":   "conversation_id",
			"foreignField": "_id",
			"as":           "conv",
		}}},
		{{Key: "$unwind", Value: "$conv"}},
		{{Key: "$match", Value: bson.M{
			"conv.participants": userID,
			"conv.type": bson.M{"$in": []string{
				model.ConversationTypePrivate,
				model.ConversationTypeGroup,
			}},
		}}},
		{{Key: "$limit", Value: 1}},
	}
	cursor, err := r.messages.Aggregate(ctx, pipeline)
	if err != nil {
		return false, fmt.Errorf("aggregate shared media membership: %w", err)
	}
	defer cursor.Close(ctx)
	if cursor.Next(ctx) {
		return true, nil
	}
	if err := cursor.Err(); err != nil {
		return false, fmt.Errorf("iterate shared media membership: %w", err)
	}
	return false, nil
}

// UserCanViewGroupImage reports whether mediaID is the profile image of a group
// this user belongs to, including a group they have left but can still see.
func (r *Repository) UserCanViewGroupImage(ctx context.Context, userID, mediaID bson.ObjectID) (bool, error) {
	err := r.conversations.FindOne(ctx, bson.M{
		"type":           model.ConversationTypeGroup,
		"image_media_id": mediaID,
		"$or": []bson.M{
			{"participants": userID},
			{"members.user_id": userID},
		},
	}, options.FindOne().SetProjection(bson.M{"_id": 1})).Err()
	if err == nil {
		return true, nil
	}
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	return false, fmt.Errorf("find group profile image: %w", err)
}

// CreateGroupConversation inserts a new active group conversation.
func (r *Repository) CreateGroupConversation(ctx context.Context, conv *model.Conversation) (*model.Conversation, error) {
	if conv == nil {
		return nil, fmt.Errorf("conversation is nil")
	}
	now := time.Now().UTC()
	if conv.CreatedAt.IsZero() {
		conv.CreatedAt = now
	}
	conv.UpdatedAt = now
	conv.Type = model.ConversationTypeGroup
	active := true
	conv.Active = &active

	result, err := r.conversations.InsertOne(ctx, conv)
	if err != nil {
		return nil, fmt.Errorf("insert group conversation: %w", err)
	}
	if oid, ok := result.InsertedID.(bson.ObjectID); ok {
		conv.ID = oid
	}
	return conv, nil
}

// UpdateGroupMeta updates name, description, and/or image on an active group.
func (r *Repository) UpdateGroupMeta(
	ctx context.Context,
	conversationID bson.ObjectID,
	name *string,
	description *string,
	imageMediaID *bson.ObjectID,
	clearImage bool,
) (*model.Conversation, error) {
	set := bson.M{"updated_at": time.Now().UTC()}
	unset := bson.M{}
	if name != nil {
		set["name"] = *name
	}
	if description != nil {
		set["description"] = *description
	}
	if clearImage {
		unset["image_media_id"] = ""
	} else if imageMediaID != nil {
		set["image_media_id"] = *imageMediaID
	}

	update := bson.M{"$set": set}
	if len(unset) > 0 {
		update["$unset"] = unset
	}

	opts := options.FindOneAndUpdate().SetReturnDocument(options.After)
	var updated model.Conversation
	err := r.conversations.FindOneAndUpdate(ctx, bson.M{
		"_id":  conversationID,
		"type": model.ConversationTypeGroup,
		"$or": []bson.M{
			{"active": true},
			{"active": bson.M{"$exists": false}},
		},
	}, update, opts).Decode(&updated)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrConversationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("update group meta: %w", err)
	}
	return &updated, nil
}

// SetGroupMemberNickname sets or clears the active member's per-group nickname.
// Empty nickname clears the field. Returns ErrConversationNotFound if the user
// is not an active member of an active/existing group.
func (r *Repository) SetGroupMemberNickname(ctx context.Context, conversationID, userID bson.ObjectID, nickname string) (*model.Conversation, error) {
	now := time.Now().UTC()
	filter := bson.M{
		"_id":  conversationID,
		"type": model.ConversationTypeGroup,
		"members": bson.M{
			"$elemMatch": bson.M{
				"user_id": userID,
				"left_at": nil,
			},
		},
	}

	var update bson.M
	if nickname == "" {
		update = bson.M{
			"$unset": bson.M{"members.$.nickname": ""},
			"$set":   bson.M{"updated_at": now},
		}
	} else {
		update = bson.M{
			"$set": bson.M{
				"members.$.nickname": nickname,
				"updated_at":         now,
			},
		}
	}

	opts := options.FindOneAndUpdate().SetReturnDocument(options.After)
	var updated model.Conversation
	err := r.conversations.FindOneAndUpdate(ctx, filter, update, opts).Decode(&updated)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrConversationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("set group member nickname: %w", err)
	}
	return &updated, nil
}

// ReplaceGroupMembership writes participants + members and optionally deactivates the group.
func (r *Repository) ReplaceGroupMembership(
	ctx context.Context,
	conversationID bson.ObjectID,
	participants []bson.ObjectID,
	members []model.GroupMember,
	active bool,
) (*model.Conversation, error) {
	now := time.Now().UTC()
	opts := options.FindOneAndUpdate().SetReturnDocument(options.After)
	var updated model.Conversation
	err := r.conversations.FindOneAndUpdate(ctx, bson.M{
		"_id":  conversationID,
		"type": model.ConversationTypeGroup,
	}, bson.M{
		"$set": bson.M{
			"participants": participants,
			"members":      members,
			"active":       active,
			"updated_at":   now,
		},
	}, opts).Decode(&updated)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrConversationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("replace group membership: %w", err)
	}
	return &updated, nil
}

// SaveGroupMessage inserts a group message (no receiver_id) and receipt rows for recipients.
func (r *Repository) SaveGroupMessage(
	ctx context.Context,
	msg *model.Message,
	recipientIDs []bson.ObjectID,
) (*model.Message, error) {
	if msg == nil {
		return nil, fmt.Errorf("message is nil")
	}
	if msg.MessageType == "" {
		msg.MessageType = model.MessageTypeText
	}
	if msg.Status == "" {
		msg.Status = model.MessageStatusSent
	}
	msg.ReceiverID = bson.ObjectID{}
	now := time.Now().UTC()
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = now
	}
	msg.UpdatedAt = now

	result, err := r.messages.InsertOne(ctx, msg)
	if err != nil {
		return nil, fmt.Errorf("insert group message: %w", err)
	}
	if oid, ok := result.InsertedID.(bson.ObjectID); ok {
		msg.ID = oid
	}

	if len(recipientIDs) == 0 {
		return msg, nil
	}

	docs := make([]any, 0, len(recipientIDs))
	for _, userID := range recipientIDs {
		docs = append(docs, model.MessageReceipt{
			MessageID:      msg.ID,
			ConversationID: msg.ConversationID,
			UserID:         userID,
			Status:         model.MessageStatusSent,
			CreatedAt:      now,
			UpdatedAt:      now,
		})
	}
	if _, err := r.messageReceipts.InsertMany(ctx, docs); err != nil {
		return nil, fmt.Errorf("insert group message receipts: %w", err)
	}
	return msg, nil
}

// MarkGroupReceiptDelivered upgrades one user's receipt from sent to delivered.
func (r *Repository) MarkGroupReceiptDelivered(
	ctx context.Context,
	messageID, userID bson.ObjectID,
	deliveredAt time.Time,
) (*model.MessageReceipt, bool, error) {
	deliveredAt = deliveredAt.UTC()
	opts := options.FindOneAndUpdate().SetReturnDocument(options.After)
	var updated model.MessageReceipt
	err := r.messageReceipts.FindOneAndUpdate(ctx, bson.M{
		"message_id": messageID,
		"user_id":    userID,
		"status":     model.MessageStatusSent,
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
		return nil, false, fmt.Errorf("mark group receipt delivered: %w", err)
	}
	return &updated, true, nil
}

// MarkGroupReceiptsRead upgrades the reader's eligible receipts to read.
func (r *Repository) MarkGroupReceiptsRead(
	ctx context.Context,
	conversationID, readerID bson.ObjectID,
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
		var updated model.MessageReceipt
		err := r.messageReceipts.FindOneAndUpdate(ctx, bson.M{
			"message_id":      id,
			"conversation_id": conversationID,
			"user_id":         readerID,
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
			return nil, fmt.Errorf("mark group receipt read: %w", err)
		}
		updatedIDs = append(updatedIDs, updated.MessageID)
	}
	return updatedIDs, nil
}

// FindReceiptsByMessageIDsForUser returns the user's receipts for the given message IDs.
func (r *Repository) FindReceiptsByMessageIDsForUser(
	ctx context.Context,
	userID bson.ObjectID,
	messageIDs []bson.ObjectID,
) (map[string]model.MessageReceipt, error) {
	out := make(map[string]model.MessageReceipt, len(messageIDs))
	if len(messageIDs) == 0 {
		return out, nil
	}
	cursor, err := r.messageReceipts.Find(ctx, bson.M{
		"user_id":    userID,
		"message_id": bson.M{"$in": messageIDs},
	})
	if err != nil {
		return nil, fmt.Errorf("find receipts by message ids: %w", err)
	}
	defer cursor.Close(ctx)
	for cursor.Next(ctx) {
		var receipt model.MessageReceipt
		if err := cursor.Decode(&receipt); err != nil {
			return nil, fmt.Errorf("decode receipt: %w", err)
		}
		out[receipt.MessageID.Hex()] = receipt
	}
	if err := cursor.Err(); err != nil {
		return nil, fmt.Errorf("iterate receipts: %w", err)
	}
	return out, nil
}

// groupUnreadVisibleMatch stages exclude receipts whose message the user deleted for themselves.
func groupUnreadVisibleMatch(userID bson.ObjectID) mongo.Pipeline {
	return mongo.Pipeline{
		{{Key: "$lookup", Value: bson.M{
			"from":         messagesCollection,
			"localField":   "message_id",
			"foreignField": "_id",
			"as":           "msg",
		}}},
		{{Key: "$unwind", Value: "$msg"}},
		{{Key: "$match", Value: bson.M{
			"msg.deleted_for": bson.M{"$nin": []bson.ObjectID{userID}},
		}}},
	}
}

// CountGroupUnreadByConversations returns unread group receipt counts for the user.
func (r *Repository) CountGroupUnreadByConversations(
	ctx context.Context,
	userID bson.ObjectID,
	conversationIDs []bson.ObjectID,
) (map[string]int64, error) {
	out := make(map[string]int64, len(conversationIDs))
	if len(conversationIDs) == 0 {
		return out, nil
	}
	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: bson.M{
			"user_id":         userID,
			"conversation_id": bson.M{"$in": conversationIDs},
			"status":          bson.M{"$ne": model.MessageStatusRead},
		}}},
	}
	pipeline = append(pipeline, groupUnreadVisibleMatch(userID)...)
	pipeline = append(pipeline, bson.D{{Key: "$group", Value: bson.M{
		"_id":   "$conversation_id",
		"count": bson.M{"$sum": 1},
	}}})
	cursor, err := r.messageReceipts.Aggregate(ctx, pipeline)
	if err != nil {
		return nil, fmt.Errorf("aggregate group unread by conversation: %w", err)
	}
	defer cursor.Close(ctx)
	for cursor.Next(ctx) {
		var row struct {
			ID    bson.ObjectID `bson:"_id"`
			Count int64         `bson:"count"`
		}
		if err := cursor.Decode(&row); err != nil {
			return nil, fmt.Errorf("decode group unread count: %w", err)
		}
		out[row.ID.Hex()] = row.Count
	}
	if err := cursor.Err(); err != nil {
		return nil, fmt.Errorf("iterate group unread counts: %w", err)
	}
	return out, nil
}

// CountGroupUnreadTotal returns all unread group receipts for the user.
func (r *Repository) CountGroupUnreadTotal(ctx context.Context, userID bson.ObjectID) (int64, error) {
	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: bson.M{
			"user_id": userID,
			"status":  bson.M{"$ne": model.MessageStatusRead},
		}}},
	}
	pipeline = append(pipeline, groupUnreadVisibleMatch(userID)...)
	pipeline = append(pipeline, bson.D{{Key: "$count", Value: "count"}})
	cursor, err := r.messageReceipts.Aggregate(ctx, pipeline)
	if err != nil {
		return 0, fmt.Errorf("count total group unread: %w", err)
	}
	defer cursor.Close(ctx)
	if !cursor.Next(ctx) {
		return 0, cursor.Err()
	}
	var row struct {
		Count int64 `bson:"count"`
	}
	if err := cursor.Decode(&row); err != nil {
		return 0, fmt.Errorf("decode total group unread: %w", err)
	}
	return row.Count, nil
}

// CountGroupUnreadInConversation returns unread group receipts for one conversation.
func (r *Repository) CountGroupUnreadInConversation(
	ctx context.Context,
	userID, conversationID bson.ObjectID,
) (int64, error) {
	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: bson.M{
			"user_id":         userID,
			"conversation_id": conversationID,
			"status":          bson.M{"$ne": model.MessageStatusRead},
		}}},
	}
	pipeline = append(pipeline, groupUnreadVisibleMatch(userID)...)
	pipeline = append(pipeline, bson.D{{Key: "$count", Value: "count"}})
	cursor, err := r.messageReceipts.Aggregate(ctx, pipeline)
	if err != nil {
		return 0, fmt.Errorf("count group conversation unread: %w", err)
	}
	defer cursor.Close(ctx)
	if !cursor.Next(ctx) {
		return 0, cursor.Err()
	}
	var row struct {
		Count int64 `bson:"count"`
	}
	if err := cursor.Decode(&row); err != nil {
		return 0, fmt.Errorf("decode group conversation unread: %w", err)
	}
	return row.Count, nil
}

// ListArchivedConversationIDs returns conversation IDs this user has archived.
func (r *Repository) ListArchivedConversationIDs(ctx context.Context, userID bson.ObjectID) ([]bson.ObjectID, error) {
	cursor, err := r.conversationUserStates.Find(ctx, bson.M{
		"user_id":  userID,
		"archived": true,
	}, options.Find().SetProjection(bson.M{"conversation_id": 1}))
	if err != nil {
		return nil, fmt.Errorf("list archived conversation ids: %w", err)
	}
	defer cursor.Close(ctx)

	out := make([]bson.ObjectID, 0)
	for cursor.Next(ctx) {
		var row struct {
			ConversationID bson.ObjectID `bson:"conversation_id"`
		}
		if err := cursor.Decode(&row); err != nil {
			return nil, fmt.Errorf("decode archived conversation id: %w", err)
		}
		if !row.ConversationID.IsZero() {
			out = append(out, row.ConversationID)
		}
	}
	if err := cursor.Err(); err != nil {
		return nil, fmt.Errorf("iterate archived conversation ids: %w", err)
	}
	return out, nil
}

// ConversationUserFlags is per-viewer pin/archive state for one conversation.
type ConversationUserFlags struct {
	Pinned   bool
	Archived bool
}

// GetConversationUserFlags returns pin/archive flags for a viewer (defaults false when missing).
func (r *Repository) GetConversationUserFlags(ctx context.Context, userID, conversationID bson.ObjectID) (ConversationUserFlags, error) {
	var doc struct {
		Pinned   bool `bson:"pinned"`
		Archived bool `bson:"archived"`
	}
	err := r.conversationUserStates.FindOne(ctx, bson.M{
		"user_id":         userID,
		"conversation_id": conversationID,
	}).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return ConversationUserFlags{}, nil
	}
	if err != nil {
		return ConversationUserFlags{}, fmt.Errorf("get conversation user flags: %w", err)
	}
	return ConversationUserFlags{Pinned: doc.Pinned, Archived: doc.Archived}, nil
}

// SetConversationArchived upserts per-user archive state for a conversation.
func (r *Repository) SetConversationArchived(ctx context.Context, userID, conversationID bson.ObjectID, archived bool) error {
	return r.setConversationUserFlag(ctx, userID, conversationID, "archived", "archived_at", archived)
}

// SetConversationPinned upserts per-user pin state for a conversation.
func (r *Repository) SetConversationPinned(ctx context.Context, userID, conversationID bson.ObjectID, pinned bool) error {
	return r.setConversationUserFlag(ctx, userID, conversationID, "pinned", "pinned_at", pinned)
}

func (r *Repository) setConversationUserFlag(
	ctx context.Context,
	userID, conversationID bson.ObjectID,
	flagKey, atKey string,
	enabled bool,
) error {
	now := time.Now().UTC()
	filter := bson.M{
		"user_id":         userID,
		"conversation_id": conversationID,
	}
	set := bson.M{
		flagKey:      enabled,
		"updated_at": now,
	}
	unset := bson.M{}
	if enabled {
		set[atKey] = now
	} else {
		unset[atKey] = ""
	}
	update := bson.M{
		"$set": set,
		"$setOnInsert": bson.M{
			"created_at": now,
		},
	}
	if len(unset) > 0 {
		update["$unset"] = unset
	}
	_, err := r.conversationUserStates.UpdateOne(ctx, filter, update, options.UpdateOne().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("set conversation %s: %w", flagKey, err)
	}
	return nil
}

// Ensure friendsrepo is referenced so callers can pass *friendsrepo.Repository
// without an unused-import issue when only the interface is used in this file.
var _ FriendshipChecker = (*friendsrepo.Repository)(nil)
