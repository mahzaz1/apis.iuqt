package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"apis.iuqt/internal/modules/chat/model"
	chatrepo "apis.iuqt/internal/modules/chat/repository"
	mediamodel "apis.iuqt/internal/modules/media/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type fakeMediaLookup struct {
	byID map[string]*mediamodel.Media
}

func (f *fakeMediaLookup) FindByID(ctx context.Context, id bson.ObjectID) (*mediamodel.Media, error) {
	if f == nil || f.byID == nil {
		return nil, nil
	}
	return f.byID[id.Hex()], nil
}

type fakeChatStore struct {
	conv        *model.Conversation
	friends     bool
	saved       *model.Message
	saveErr     error
	updateErr   error
	findErr     error
	friendsErr  error
	lastMessage time.Time
}

func (f *fakeChatStore) CreatePrivateConversation(ctx context.Context, userA, userB bson.ObjectID) (*model.Conversation, bool, error) {
	return nil, false, errors.New("not implemented")
}
func (f *fakeChatStore) FindConversationByID(ctx context.Context, id bson.ObjectID) (*model.Conversation, error) {
	if f.findErr != nil {
		return nil, f.findErr
	}
	if f.conv == nil || f.conv.ID != id {
		return nil, nil
	}
	return f.conv, nil
}
func (f *fakeChatStore) AreFriends(ctx context.Context, userA, userB bson.ObjectID) (bool, error) {
	if f.friendsErr != nil {
		return false, f.friendsErr
	}
	return f.friends, nil
}
func (f *fakeChatStore) SaveMessage(ctx context.Context, msg *model.Message) (*model.Message, error) {
	if f.saveErr != nil {
		return nil, f.saveErr
	}
	cp := *msg
	if cp.ID.IsZero() {
		cp.ID = bson.NewObjectID()
	}
	f.saved = &cp
	return &cp, nil
}
func (f *fakeChatStore) UpdateLastMessageAt(ctx context.Context, conversationID bson.ObjectID, at time.Time) error {
	if f.updateErr != nil {
		return f.updateErr
	}
	f.lastMessage = at
	return nil
}
func (f *fakeChatStore) MarkMessageDelivered(ctx context.Context, messageID bson.ObjectID, at time.Time) (*model.Message, bool, error) {
	return nil, false, errors.New("not implemented")
}
func (f *fakeChatStore) FindMessagesByIDs(ctx context.Context, ids []bson.ObjectID) ([]model.Message, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) MarkMessagesRead(ctx context.Context, conversationID, receiverID bson.ObjectID, messageIDs []bson.ObjectID, readAt time.Time) ([]bson.ObjectID, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) CountUnreadInConversation(ctx context.Context, receiverID, conversationID bson.ObjectID) (int64, error) {
	return 0, errors.New("not implemented")
}
func (f *fakeChatStore) CountUnreadTotal(ctx context.Context, receiverID bson.ObjectID) (int64, error) {
	return 0, errors.New("not implemented")
}
func (f *fakeChatStore) ListConversationsByUser(ctx context.Context, userID bson.ObjectID, limit, offset int64) ([]model.Conversation, int64, error) {
	return nil, 0, errors.New("not implemented")
}
func (f *fakeChatStore) FindLatestMessagesByConversationIDs(ctx context.Context, conversationIDs []bson.ObjectID) (map[string]*model.Message, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) CountUnreadByConversations(ctx context.Context, receiverID bson.ObjectID, conversationIDs []bson.ObjectID) (map[string]int64, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) FriendIDsAmong(ctx context.Context, userID bson.ObjectID, otherIDs []bson.ObjectID) (map[string]bool, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) ListMessagesByConversationAfter(ctx context.Context, conversationID bson.ObjectID, after *chatrepo.MessageCursor, limit int64) ([]model.Message, error) {
	return nil, errors.New("not implemented")
}

func TestSendImageMessageSuccess(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	receiver := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	mediaID := bson.NewObjectID()

	store := &fakeChatStore{
		conv: &model.Conversation{
			ID:           conversationID,
			Type:         model.ConversationTypePrivate,
			Participants: []bson.ObjectID{sender, receiver},
		},
		friends: true,
	}
	media := &fakeMediaLookup{byID: map[string]*mediamodel.Media{
		mediaID.Hex(): {
			ID:       mediaID,
			OwnerID:  sender,
			Category: mediamodel.CategoryImage,
		},
	}}

	svc := newServiceWithDeps(store, media)
	got, err := svc.SendImageMessage(t.Context(), SendImageInput{
		SenderID:       sender,
		ConversationID: conversationID.Hex(),
		MediaID:        mediaID.Hex(),
		Type:           model.MessageTypeImage,
	})
	if err != nil {
		t.Fatalf("SendImageMessage: %v", err)
	}
	if got.MessageType != model.MessageTypeImage || got.MediaID == nil || *got.MediaID != mediaID.Hex() {
		t.Fatalf("unexpected response: %+v", got)
	}
	if got.URL == nil || *got.URL != "/api/v1/media/"+mediaID.Hex() {
		t.Fatalf("unexpected url: %+v", got.URL)
	}
	if store.saved == nil || store.saved.MediaID == nil || *store.saved.MediaID != mediaID {
		t.Fatalf("message not saved with media_id")
	}
	if store.lastMessage.IsZero() {
		t.Fatal("expected conversation last_message_at update")
	}
}

func TestSendImageMessageRejectsForeignMedia(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	mediaID := bson.NewObjectID()
	svc := newServiceWithDeps(&fakeChatStore{}, &fakeMediaLookup{byID: map[string]*mediamodel.Media{
		mediaID.Hex(): {ID: mediaID, OwnerID: bson.NewObjectID(), Category: mediamodel.CategoryImage},
	}})

	_, err := svc.SendImageMessage(t.Context(), SendImageInput{
		SenderID:       sender,
		ConversationID: bson.NewObjectID().Hex(),
		MediaID:        mediaID.Hex(),
		Type:           model.MessageTypeImage,
	})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestSendImageMessageRejectsNonImageMedia(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	cases := []string{mediamodel.CategoryVideo, mediamodel.CategoryAudio}
	for _, category := range cases {
		category := category
		t.Run(category, func(t *testing.T) {
			t.Parallel()
			mediaID := bson.NewObjectID()
			svc := newServiceWithDeps(&fakeChatStore{}, &fakeMediaLookup{byID: map[string]*mediamodel.Media{
				mediaID.Hex(): {ID: mediaID, OwnerID: sender, Category: category},
			}})
			_, err := svc.SendImageMessage(t.Context(), SendImageInput{
				SenderID:       sender,
				ConversationID: bson.NewObjectID().Hex(),
				MediaID:        mediaID.Hex(),
			})
			if !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("expected ErrInvalidInput, got %v", err)
			}
		})
	}
}

func TestSendImageMessageRejectsNonParticipant(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	mediaID := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	store := &fakeChatStore{
		conv: &model.Conversation{
			ID:           conversationID,
			Type:         model.ConversationTypePrivate,
			Participants: []bson.ObjectID{bson.NewObjectID(), bson.NewObjectID()},
		},
		friends: true,
	}
	svc := newServiceWithDeps(store, &fakeMediaLookup{byID: map[string]*mediamodel.Media{
		mediaID.Hex(): {ID: mediaID, OwnerID: sender, Category: mediamodel.CategoryImage},
	}})

	_, err := svc.SendImageMessage(t.Context(), SendImageInput{
		SenderID:       sender,
		ConversationID: conversationID.Hex(),
		MediaID:        mediaID.Hex(),
		Type:           model.MessageTypeImage,
	})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestSendImageMessageRejectsInvalidIDsAndType(t *testing.T) {
	t.Parallel()

	svc := newServiceWithDeps(&fakeChatStore{}, &fakeMediaLookup{})
	sender := bson.NewObjectID()

	_, err := svc.SendImageMessage(t.Context(), SendImageInput{
		SenderID: sender, ConversationID: "bad", MediaID: bson.NewObjectID().Hex(), Type: "image",
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bad conversation: %v", err)
	}

	_, err = svc.SendImageMessage(t.Context(), SendImageInput{
		SenderID: sender, ConversationID: bson.NewObjectID().Hex(), MediaID: "bad", Type: "image",
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bad media: %v", err)
	}

	_, err = svc.SendMediaMessage(t.Context(), SendMediaInput{
		SenderID: sender, ConversationID: bson.NewObjectID().Hex(), MediaID: bson.NewObjectID().Hex(), Type: "file",
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bad type: %v", err)
	}

	_, err = svc.SendImageMessage(t.Context(), SendImageInput{
		SenderID: sender, ConversationID: bson.NewObjectID().Hex(), MediaID: bson.NewObjectID().Hex(),
	})
	if !errors.Is(err, ErrMediaNotFound) {
		t.Fatalf("missing media: %v", err)
	}
}

func TestImageHistoryAndListIncludeMediaID(t *testing.T) {
	t.Parallel()

	mediaID := bson.NewObjectID()
	msg := model.Message{
		ID:             bson.NewObjectID(),
		ConversationID: bson.NewObjectID(),
		SenderID:       bson.NewObjectID(),
		ReceiverID:     bson.NewObjectID(),
		MessageType:    model.MessageTypeImage,
		MediaID:        &mediaID,
		Status:         model.MessageStatusSent,
		CreatedAt:      time.Now().UTC(),
	}

	item := toHistoryMessageItem(msg)
	if item.MediaID == nil || *item.MediaID != mediaID.Hex() {
		t.Fatalf("history media_id: %+v", item)
	}
	if item.URL == nil || *item.URL != "/api/v1/media/"+mediaID.Hex() {
		t.Fatalf("history url: %+v", item.URL)
	}

	summary := toLastMessageSummary(&msg)
	if summary == nil || summary.MediaID == nil || *summary.MediaID != mediaID.Hex() {
		t.Fatalf("list summary: %+v", summary)
	}
	if summary.MessageType != model.MessageTypeImage {
		t.Fatalf("message_type=%q", summary.MessageType)
	}
}

func TestOfflineHistoryExposesImageForReceiver(t *testing.T) {
	t.Parallel()

	mediaID := bson.NewObjectID()
	msg := model.Message{
		ID:             bson.NewObjectID(),
		ConversationID: bson.NewObjectID(),
		SenderID:       bson.NewObjectID(),
		ReceiverID:     bson.NewObjectID(),
		MessageType:    model.MessageTypeImage,
		MediaID:        &mediaID,
		Status:         model.MessageStatusSent,
		CreatedAt:      time.Now().UTC(),
	}
	page := buildMessageHistoryPage([]model.Message{msg}, 20)
	if len(page.Items) != 1 || page.Items[0].MediaID == nil {
		t.Fatalf("expected image in history page: %+v", page.Items)
	}
}
