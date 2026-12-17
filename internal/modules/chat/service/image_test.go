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
func (f *fakeChatStore) EnsureSelfConversation(ctx context.Context, userID bson.ObjectID) (*model.Conversation, bool, error) {
	return &model.Conversation{
		ID:           bson.NewObjectID(),
		Type:         model.ConversationTypeSelf,
		Participants: []bson.ObjectID{userID},
	}, false, nil
}
func (f *fakeChatStore) ClearLastMessageAt(ctx context.Context, conversationID bson.ObjectID) error {
	return nil
}
func (f *fakeChatStore) CreateGroupConversation(ctx context.Context, conv *model.Conversation) (*model.Conversation, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) UpdateGroupMeta(ctx context.Context, conversationID bson.ObjectID, name, description *string, imageMediaID *bson.ObjectID, clearImage bool) (*model.Conversation, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) ReplaceGroupMembership(ctx context.Context, conversationID bson.ObjectID, participants []bson.ObjectID, members []model.GroupMember, active bool) (*model.Conversation, error) {
	if f.conv == nil || f.conv.ID != conversationID {
		return nil, chatrepo.ErrConversationNotFound
	}
	f.conv.Participants = append([]bson.ObjectID{}, participants...)
	f.conv.Members = append([]model.GroupMember{}, members...)
	f.conv.Active = &active
	f.conv.UpdatedAt = time.Now().UTC()
	cp := *f.conv
	return &cp, nil
}
func (f *fakeChatStore) SetGroupMemberNickname(ctx context.Context, conversationID, userID bson.ObjectID, nickname string) (*model.Conversation, error) {
	if f.conv == nil || f.conv.ID != conversationID {
		return nil, chatrepo.ErrConversationNotFound
	}
	found := false
	for i := range f.conv.Members {
		if f.conv.Members[i].UserID == userID && f.conv.Members[i].IsActive() {
			f.conv.Members[i].Nickname = nickname
			found = true
			break
		}
	}
	if !found {
		return nil, chatrepo.ErrConversationNotFound
	}
	f.conv.UpdatedAt = time.Now().UTC()
	cp := *f.conv
	return &cp, nil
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
func (f *fakeChatStore) SaveGroupMessage(ctx context.Context, msg *model.Message, recipientIDs []bson.ObjectID) (*model.Message, error) {
	if f.saveErr != nil {
		return nil, f.saveErr
	}
	cp := *msg
	if cp.ID.IsZero() {
		cp.ID = bson.NewObjectID()
	}
	cp.ReceiverID = bson.ObjectID{}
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
func (f *fakeChatStore) MarkGroupReceiptDelivered(ctx context.Context, messageID, userID bson.ObjectID, deliveredAt time.Time) (*model.MessageReceipt, bool, error) {
	return nil, false, errors.New("not implemented")
}
func (f *fakeChatStore) FindMessagesByIDs(ctx context.Context, ids []bson.ObjectID) ([]model.Message, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) AggregateOutgoingGroupStatuses(ctx context.Context, messageIDs []bson.ObjectID) (map[string]string, error) {
	return map[string]string{}, nil
}

func (f *fakeChatStore) FindReceiptsByMessageIDsForUser(ctx context.Context, userID bson.ObjectID, messageIDs []bson.ObjectID) (map[string]model.MessageReceipt, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) MarkMessagesRead(ctx context.Context, conversationID, receiverID bson.ObjectID, messageIDs []bson.ObjectID, readAt time.Time) ([]bson.ObjectID, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) MarkGroupReceiptsRead(ctx context.Context, conversationID, readerID bson.ObjectID, messageIDs []bson.ObjectID, readAt time.Time) ([]bson.ObjectID, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) MarkMessagesDeletedForUser(ctx context.Context, conversationID, userID bson.ObjectID, messageIDs []bson.ObjectID, deletedAt time.Time) error {
	return nil
}
func (f *fakeChatStore) MarkMessagesDeletedForEveryone(ctx context.Context, conversationID, senderID bson.ObjectID, messageIDs []bson.ObjectID, deletedAt time.Time) error {
	return nil
}
func (f *fakeChatStore) UpdateMessageContent(ctx context.Context, conversationID, messageID, senderID bson.ObjectID, content string, editedAt time.Time) (*model.Message, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) MarkAllMessagesDeletedForUser(ctx context.Context, conversationID, userID bson.ObjectID, deletedAt time.Time) error {
	return nil
}
func (f *fakeChatStore) HideConversationForUser(ctx context.Context, conversationID, userID bson.ObjectID) error {
	return nil
}
func (f *fakeChatStore) ClearConversationHiddenForUsers(ctx context.Context, conversationID bson.ObjectID, userIDs []bson.ObjectID) error {
	return nil
}
func (f *fakeChatStore) CountUnreadInConversation(ctx context.Context, receiverID, conversationID bson.ObjectID) (int64, error) {
	return 0, errors.New("not implemented")
}
func (f *fakeChatStore) CountGroupUnreadInConversation(ctx context.Context, userID, conversationID bson.ObjectID) (int64, error) {
	return 0, errors.New("not implemented")
}
func (f *fakeChatStore) CountUnreadTotal(ctx context.Context, receiverID bson.ObjectID) (int64, error) {
	return 0, errors.New("not implemented")
}
func (f *fakeChatStore) CountGroupUnreadTotal(ctx context.Context, userID bson.ObjectID) (int64, error) {
	return 0, nil
}
func (f *fakeChatStore) ListConversationsByUser(ctx context.Context, userID bson.ObjectID, limit, offset int64, archivedOnly bool) ([]chatrepo.ListedConversation, int64, error) {
	return nil, 0, errors.New("not implemented")
}
func (f *fakeChatStore) SetConversationArchived(ctx context.Context, userID, conversationID bson.ObjectID, archived bool) error {
	return nil
}
func (f *fakeChatStore) SetConversationPinned(ctx context.Context, userID, conversationID bson.ObjectID, pinned bool) error {
	return nil
}
func (f *fakeChatStore) GetConversationUserFlags(ctx context.Context, userID, conversationID bson.ObjectID) (chatrepo.ConversationUserFlags, error) {
	return chatrepo.ConversationUserFlags{}, nil
}
func (f *fakeChatStore) FindLatestMessagesByConversationIDs(ctx context.Context, conversationIDs []bson.ObjectID, viewerID bson.ObjectID) (map[string]*model.Message, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) CountUnreadByConversations(ctx context.Context, receiverID bson.ObjectID, conversationIDs []bson.ObjectID) (map[string]int64, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) CountGroupUnreadByConversations(ctx context.Context, userID bson.ObjectID, conversationIDs []bson.ObjectID) (map[string]int64, error) {
	return map[string]int64{}, nil
}
func (f *fakeChatStore) FriendIDsAmong(ctx context.Context, userID bson.ObjectID, otherIDs []bson.ObjectID) (map[string]bool, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) ListMessagesByConversationAfter(ctx context.Context, conversationID bson.ObjectID, viewerID bson.ObjectID, after *chatrepo.MessageCursor, limit int64) ([]model.Message, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) ListMessagesByConversationBefore(ctx context.Context, conversationID bson.ObjectID, viewerID bson.ObjectID, before *chatrepo.MessageCursor, limit int64) ([]model.Message, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) SearchMessagesInConversation(ctx context.Context, conversationID bson.ObjectID, viewerID bson.ObjectID, filter chatrepo.MessageSearchFilter) ([]model.Message, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) ListConversationMediaByTypes(ctx context.Context, conversationID bson.ObjectID, viewerID bson.ObjectID, messageTypes []string, before *chatrepo.MessageCursor, limit int64) ([]model.Message, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) CountConversationMediaByTypes(ctx context.Context, conversationID bson.ObjectID, viewerID bson.ObjectID, messageTypes []string) (int64, error) {
	return 0, errors.New("not implemented")
}
func (f *fakeChatStore) ListConversationLinkMessages(ctx context.Context, conversationID bson.ObjectID, viewerID bson.ObjectID, before *chatrepo.MessageCursor, limit int64) ([]model.Message, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeChatStore) CountConversationLinkMessages(ctx context.Context, conversationID bson.ObjectID, viewerID bson.ObjectID) (int64, error) {
	return 0, errors.New("not implemented")
}
func (f *fakeChatStore) UserTouchedGroup(ctx context.Context, userID, conversationID bson.ObjectID) (bool, error) {
	return false, nil
}
func (f *fakeChatStore) EnsureSoftLeftGroupMember(ctx context.Context, conversationID, userID bson.ObjectID) (*model.Conversation, error) {
	return f.conv, nil
}
func (f *fakeChatStore) ReplacePinnedMessages(ctx context.Context, conversationID bson.ObjectID, pins []model.PinnedMessage) error {
	if f.conv == nil || f.conv.ID != conversationID {
		return chatrepo.ErrConversationNotFound
	}
	f.conv.PinnedMessages = append([]model.PinnedMessage{}, pins...)
	return nil
}
func (f *fakeChatStore) SweepExpiredPinnedMessages(ctx context.Context, now time.Time) ([]chatrepo.ExpiredPinnedRemoval, error) {
	return nil, nil
}
func (f *fakeChatStore) StarMessage(ctx context.Context, userID, conversationID, messageID bson.ObjectID, starredAt time.Time) (*model.StarredMessage, error) {
	return &model.StarredMessage{
		UserID: userID, ConversationID: conversationID, MessageID: messageID, StarredAt: starredAt,
	}, nil
}
func (f *fakeChatStore) UnstarMessage(ctx context.Context, userID, messageID bson.ObjectID) (bool, error) {
	return true, nil
}
func (f *fakeChatStore) ListStarredMessageIDsAmong(ctx context.Context, userID bson.ObjectID, messageIDs []bson.ObjectID) (map[string]bool, error) {
	return map[string]bool{}, nil
}
func (f *fakeChatStore) ListStarredMessages(ctx context.Context, userID bson.ObjectID, conversationID *bson.ObjectID, limit, offset int64) ([]model.StarredMessage, int64, error) {
	return nil, 0, nil
}
func (f *fakeChatStore) DeleteStarsForUserMessages(ctx context.Context, userID bson.ObjectID, messageIDs []bson.ObjectID) error {
	return nil
}
func (f *fakeChatStore) DeleteStarsForUserConversation(ctx context.Context, userID, conversationID bson.ObjectID) error {
	return nil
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
