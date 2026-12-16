package service

import (
	"context"
	"testing"
	"time"

	"apis.iuqt/internal/modules/chat/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type starChatStore struct {
	fakeChatStore
	stars map[string]model.StarredMessage // user|message -> star
}

func (s *starChatStore) key(userID, messageID bson.ObjectID) string {
	return userID.Hex() + "|" + messageID.Hex()
}

func (s *starChatStore) StarMessage(ctx context.Context, userID, conversationID, messageID bson.ObjectID, starredAt time.Time) (*model.StarredMessage, error) {
	if s.stars == nil {
		s.stars = map[string]model.StarredMessage{}
	}
	row := model.StarredMessage{
		UserID:         userID,
		ConversationID: conversationID,
		MessageID:      messageID,
		StarredAt:      starredAt,
	}
	s.stars[s.key(userID, messageID)] = row
	return &row, nil
}

func (s *starChatStore) UnstarMessage(ctx context.Context, userID, messageID bson.ObjectID) (bool, error) {
	if s.stars == nil {
		return false, nil
	}
	k := s.key(userID, messageID)
	if _, ok := s.stars[k]; !ok {
		return false, nil
	}
	delete(s.stars, k)
	return true, nil
}

func (s *starChatStore) ListStarredMessageIDsAmong(ctx context.Context, userID bson.ObjectID, messageIDs []bson.ObjectID) (map[string]bool, error) {
	out := map[string]bool{}
	for _, id := range messageIDs {
		if _, ok := s.stars[s.key(userID, id)]; ok {
			out[id.Hex()] = true
		}
	}
	return out, nil
}

func (s *starChatStore) ListStarredMessages(ctx context.Context, userID bson.ObjectID, conversationID *bson.ObjectID, limit, offset int64) ([]model.StarredMessage, int64, error) {
	items := make([]model.StarredMessage, 0)
	for _, row := range s.stars {
		if row.UserID != userID {
			continue
		}
		if conversationID != nil && row.ConversationID != *conversationID {
			continue
		}
		items = append(items, row)
	}
	total := int64(len(items))
	if offset >= total {
		return nil, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return items[offset:end], total, nil
}

func (s *starChatStore) FindMessagesByIDs(ctx context.Context, ids []bson.ObjectID) ([]model.Message, error) {
	if s.saved == nil {
		return nil, nil
	}
	for _, id := range ids {
		if s.saved.ID == id {
			return []model.Message{*s.saved}, nil
		}
	}
	return nil, nil
}

func TestStarMessageIsPrivateAndListable(t *testing.T) {
	t.Parallel()

	user := bson.NewObjectID()
	peer := bson.NewObjectID()
	convID := bson.NewObjectID()
	msgID := bson.NewObjectID()
	store := &starChatStore{
		fakeChatStore: fakeChatStore{
			friends: true,
			conv: &model.Conversation{
				ID:           convID,
				Type:         model.ConversationTypePrivate,
				Participants: []bson.ObjectID{user, peer},
			},
			saved: &model.Message{
				ID:             msgID,
				ConversationID: convID,
				SenderID:       peer,
				ReceiverID:     user,
				MessageType:    model.MessageTypeText,
				Content:        "hello",
				Status:         model.MessageStatusDelivered,
				CreatedAt:      time.Now().UTC(),
				UpdatedAt:      time.Now().UTC(),
			},
		},
	}
	svc := New(store, nil, nil, nil, nil)

	got, err := svc.StarMessage(t.Context(), StarMessageInput{
		UserID:         user,
		ConversationID: convID.Hex(),
		MessageID:      msgID.Hex(),
	})
	if err != nil {
		t.Fatalf("StarMessage: %v", err)
	}
	if !got.Starred || got.MessageID != msgID.Hex() {
		t.Fatalf("unexpected star result: %+v", got)
	}

	list, err := svc.ListStarredMessages(t.Context(), ListStarredMessagesInput{UserID: user})
	if err != nil {
		t.Fatalf("ListStarredMessages: %v", err)
	}
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].Content != "hello" {
		t.Fatalf("list=%+v", list)
	}

	// Peer has an empty personal list.
	peerList, err := svc.ListStarredMessages(t.Context(), ListStarredMessagesInput{UserID: peer})
	if err != nil {
		t.Fatalf("peer list: %v", err)
	}
	if peerList.Total != 0 || len(peerList.Items) != 0 {
		t.Fatalf("peer should not see stars: %+v", peerList)
	}

	unstar, err := svc.UnstarMessage(t.Context(), UnstarMessageInput{
		UserID:         user,
		ConversationID: convID.Hex(),
		MessageID:      msgID.Hex(),
	})
	if err != nil {
		t.Fatalf("UnstarMessage: %v", err)
	}
	if unstar.Starred {
		t.Fatal("expected starred=false")
	}
}

func TestStarMessageRejectsDeleted(t *testing.T) {
	t.Parallel()

	user := bson.NewObjectID()
	peer := bson.NewObjectID()
	convID := bson.NewObjectID()
	msgID := bson.NewObjectID()
	now := time.Now().UTC()
	store := &starChatStore{
		fakeChatStore: fakeChatStore{
			friends: true,
			conv: &model.Conversation{
				ID:           convID,
				Type:         model.ConversationTypePrivate,
				Participants: []bson.ObjectID{user, peer},
			},
			saved: &model.Message{
				ID:                   msgID,
				ConversationID:       convID,
				SenderID:             peer,
				ReceiverID:           user,
				MessageType:          model.MessageTypeText,
				DeletedForEveryoneAt: &now,
				CreatedAt:            now,
				UpdatedAt:            now,
			},
		},
	}
	svc := New(store, nil, nil, nil, nil)
	_, err := svc.StarMessage(t.Context(), StarMessageInput{
		UserID:         user,
		ConversationID: convID.Hex(),
		MessageID:      msgID.Hex(),
	})
	if err == nil {
		t.Fatal("expected error starring deleted message")
	}
}
