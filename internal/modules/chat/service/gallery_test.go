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

type galleryChatStore struct {
	fakeChatStore
	messages []model.Message
}

func (g *galleryChatStore) FindConversationByID(ctx context.Context, id bson.ObjectID) (*model.Conversation, error) {
	if g.conv == nil || g.conv.ID != id {
		return nil, nil
	}
	cp := *g.conv
	return &cp, nil
}

func (g *galleryChatStore) ListConversationMediaByTypes(
	ctx context.Context,
	conversationID bson.ObjectID,
	viewerID bson.ObjectID,
	messageTypes []string,
	before *chatrepo.MessageCursor,
	limit int64,
) ([]model.Message, error) {
	typeSet := map[string]struct{}{}
	for _, t := range messageTypes {
		typeSet[t] = struct{}{}
	}
	var out []model.Message
	for i := len(g.messages) - 1; i >= 0; i-- {
		msg := g.messages[i]
		if msg.ConversationID != conversationID {
			continue
		}
		if messageDeletedFor(msg, viewerID) || messageDeletedForEveryone(msg) {
			continue
		}
		if _, ok := typeSet[msg.MessageType]; !ok {
			continue
		}
		if msg.MediaID == nil {
			continue
		}
		if before != nil {
			if !msg.CreatedAt.Before(before.CreatedAt) && !(msg.CreatedAt.Equal(before.CreatedAt) && objectIDLess(msg.ID, before.ID)) {
				continue
			}
		}
		out = append(out, msg)
		if int64(len(out)) >= limit {
			break
		}
	}
	return out, nil
}

func objectIDLess(a, b bson.ObjectID) bool {
	for i := 0; i < len(a); i++ {
		if a[i] < b[i] {
			return true
		}
		if a[i] > b[i] {
			return false
		}
	}
	return false
}

func (g *galleryChatStore) CountConversationMediaByTypes(
	ctx context.Context,
	conversationID bson.ObjectID,
	viewerID bson.ObjectID,
	messageTypes []string,
) (int64, error) {
	typeSet := map[string]struct{}{}
	for _, t := range messageTypes {
		typeSet[t] = struct{}{}
	}
	var n int64
	for _, msg := range g.messages {
		if msg.ConversationID != conversationID {
			continue
		}
		if messageDeletedFor(msg, viewerID) || messageDeletedForEveryone(msg) {
			continue
		}
		if _, ok := typeSet[msg.MessageType]; !ok || msg.MediaID == nil {
			continue
		}
		n++
	}
	return n, nil
}

func (g *galleryChatStore) ListConversationLinkMessages(
	ctx context.Context,
	conversationID bson.ObjectID,
	viewerID bson.ObjectID,
	before *chatrepo.MessageCursor,
	limit int64,
) ([]model.Message, error) {
	var out []model.Message
	for i := len(g.messages) - 1; i >= 0; i-- {
		msg := g.messages[i]
		if msg.ConversationID != conversationID || msg.MessageType != model.MessageTypeText {
			continue
		}
		if messageDeletedFor(msg, viewerID) || messageDeletedForEveryone(msg) {
			continue
		}
		if len(extractURLsFromContent(msg.Content)) == 0 {
			continue
		}
		if before != nil {
			if !msg.CreatedAt.Before(before.CreatedAt) && !(msg.CreatedAt.Equal(before.CreatedAt) && objectIDLess(msg.ID, before.ID)) {
				continue
			}
		}
		out = append(out, msg)
		if int64(len(out)) >= limit {
			break
		}
	}
	return out, nil
}

func (g *galleryChatStore) CountConversationLinkMessages(
	ctx context.Context,
	conversationID bson.ObjectID,
	viewerID bson.ObjectID,
) (int64, error) {
	var n int64
	for _, msg := range g.messages {
		if msg.ConversationID != conversationID || msg.MessageType != model.MessageTypeText {
			continue
		}
		if messageDeletedFor(msg, viewerID) || messageDeletedForEveryone(msg) {
			continue
		}
		if len(extractURLsFromContent(msg.Content)) == 0 {
			continue
		}
		n++
	}
	return n, nil
}

func TestListConversationMediaImagesAndCounts(t *testing.T) {
	t.Parallel()

	viewer := bson.NewObjectID()
	peer := bson.NewObjectID()
	convID := bson.NewObjectID()
	mediaA := bson.NewObjectID()
	mediaB := bson.NewObjectID()
	mediaVid := bson.NewObjectID()
	now := time.Now().UTC()

	store := &galleryChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID:           convID,
				Type:         model.ConversationTypePrivate,
				Participants: []bson.ObjectID{viewer, peer},
			},
			friends: true,
		},
		messages: []model.Message{
			{
				ID: bson.NewObjectID(), ConversationID: convID, SenderID: peer, ReceiverID: viewer,
				MessageType: model.MessageTypeImage, MediaID: &mediaA,
				Status: model.MessageStatusSent, CreatedAt: now.Add(-2 * time.Minute), UpdatedAt: now,
			},
			{
				ID: bson.NewObjectID(), ConversationID: convID, SenderID: viewer, ReceiverID: peer,
				MessageType: model.MessageTypeImage, MediaID: &mediaB,
				Status: model.MessageStatusSent, CreatedAt: now.Add(-time.Minute), UpdatedAt: now,
			},
			{
				ID: bson.NewObjectID(), ConversationID: convID, SenderID: peer, ReceiverID: viewer,
				MessageType: model.MessageTypeVideo, MediaID: &mediaVid,
				Status: model.MessageStatusSent, CreatedAt: now, UpdatedAt: now,
			},
			{
				ID: bson.NewObjectID(), ConversationID: convID, SenderID: peer, ReceiverID: viewer,
				MessageType: model.MessageTypeText, Content: "see https://example.com/a and https://example.com/b",
				Status: model.MessageStatusSent, CreatedAt: now, UpdatedAt: now,
			},
		},
	}
	mediaLookup := &fakeMediaLookup{
		byID: map[string]*mediamodel.Media{
			mediaA.Hex(): {ID: mediaA, OwnerID: peer, Category: mediamodel.CategoryImage, OriginalFilename: "a.jpg", MIMEType: "image/jpeg", FileSize: 10},
			mediaB.Hex(): {ID: mediaB, OwnerID: viewer, Category: mediamodel.CategoryImage, OriginalFilename: "b.png", MIMEType: "image/png", FileSize: 20},
			mediaVid.Hex(): {ID: mediaVid, OwnerID: peer, Category: mediamodel.CategoryVideo, OriginalFilename: "c.mp4", MIMEType: "video/mp4", FileSize: 30},
		},
	}
	svc := newServiceWithDeps(store, mediaLookup)

	got, err := svc.ListConversationMedia(t.Context(), ListConversationMediaInput{
		UserID: viewer, ConversationID: convID.Hex(), Type: "image", LimitRaw: "40",
	})
	if err != nil {
		t.Fatalf("ListConversationMedia: %v", err)
	}
	if got.Type != "image" || len(got.Items) != 2 {
		t.Fatalf("items=%d type=%s", len(got.Items), got.Type)
	}
	if got.Counts == nil || got.Counts.Image != 2 || got.Counts.Video != 1 || got.Counts.Links != 1 {
		t.Fatalf("counts=%+v", got.Counts)
	}
	if got.Items[0].MediaID == nil || got.Items[0].URL == nil {
		t.Fatal("expected media id/url on image items")
	}
	if got.HasMore {
		t.Fatal("unexpected has_more")
	}
}

func TestListConversationMediaLinksExplodeURLs(t *testing.T) {
	t.Parallel()

	viewer := bson.NewObjectID()
	peer := bson.NewObjectID()
	convID := bson.NewObjectID()
	now := time.Now().UTC()
	store := &galleryChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID: convID, Type: model.ConversationTypePrivate,
				Participants: []bson.ObjectID{viewer, peer},
			},
		},
		messages: []model.Message{{
			ID: bson.NewObjectID(), ConversationID: convID, SenderID: peer, ReceiverID: viewer,
			MessageType: model.MessageTypeText,
			Content:     "check https://example.com/docs and also http://foo.test/x.",
			Status:      model.MessageStatusSent, CreatedAt: now, UpdatedAt: now,
		}},
	}
	svc := newServiceWithDeps(store, nil)

	got, err := svc.ListConversationMedia(t.Context(), ListConversationMediaInput{
		UserID: viewer, ConversationID: convID.Hex(), Type: "links", IncludeCountsRaw: "0",
	})
	if err != nil {
		t.Fatalf("links: %v", err)
	}
	if len(got.Items) != 2 {
		t.Fatalf("expected 2 link items, got %d: %+v", len(got.Items), got.Items)
	}
	if got.Items[0].LinkURL == nil || *got.Items[0].LinkURL != "https://example.com/docs" {
		t.Fatalf("first link=%v", got.Items[0].LinkURL)
	}
	if got.Items[1].LinkURL == nil || *got.Items[1].LinkURL != "http://foo.test/x" {
		t.Fatalf("second link should trim trailing punct: %v", got.Items[1].LinkURL)
	}
	if got.Counts != nil {
		t.Fatal("counts should be omitted when include_counts=0")
	}
}

func TestListConversationMediaRejectsBadTypeAndNonParticipant(t *testing.T) {
	t.Parallel()

	viewer := bson.NewObjectID()
	convID := bson.NewObjectID()
	store := &galleryChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID: convID, Type: model.ConversationTypePrivate,
				Participants: []bson.ObjectID{bson.NewObjectID(), bson.NewObjectID()},
			},
		},
	}
	svc := newServiceWithDeps(store, nil)

	_, err := svc.ListConversationMedia(t.Context(), ListConversationMediaInput{
		UserID: viewer, ConversationID: convID.Hex(), Type: "image",
	})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}

	_, err = svc.ListConversationMedia(t.Context(), ListConversationMediaInput{
		UserID: viewer, ConversationID: convID.Hex(), Type: "photos",
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestListConversationMediaSkipsDeletedAndPaginates(t *testing.T) {
	t.Parallel()

	viewer := bson.NewObjectID()
	peer := bson.NewObjectID()
	convID := bson.NewObjectID()
	now := time.Now().UTC()
	deletedAt := now
	m1, m2, m3 := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	id1, id2, id3 := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()

	store := &galleryChatStore{
		fakeChatStore: fakeChatStore{
			conv: &model.Conversation{
				ID: convID, Type: model.ConversationTypePrivate,
				Participants: []bson.ObjectID{viewer, peer},
			},
		},
		messages: []model.Message{
			{
				ID: id1, ConversationID: convID, SenderID: peer, ReceiverID: viewer,
				MessageType: model.MessageTypeAudio, MediaID: &m1,
				CreatedAt: now.Add(-3 * time.Minute), UpdatedAt: now, Status: model.MessageStatusSent,
			},
			{
				ID: id2, ConversationID: convID, SenderID: peer, ReceiverID: viewer,
				MessageType: model.MessageTypeAudio, MediaID: &m2,
				DeletedForEveryoneAt: &deletedAt,
				CreatedAt:            now.Add(-2 * time.Minute), UpdatedAt: now, Status: model.MessageStatusSent,
			},
			{
				ID: id3, ConversationID: convID, SenderID: peer, ReceiverID: viewer,
				MessageType: model.MessageTypeAudio, MediaID: &m3,
				CreatedAt: now.Add(-time.Minute), UpdatedAt: now, Status: model.MessageStatusSent,
			},
		},
	}
	svc := newServiceWithDeps(store, &fakeMediaLookup{byID: map[string]*mediamodel.Media{
		m1.Hex(): {ID: m1, Category: mediamodel.CategoryAudio},
		m3.Hex(): {ID: m3, Category: mediamodel.CategoryAudio},
	}})

	page1, err := svc.ListConversationMedia(t.Context(), ListConversationMediaInput{
		UserID: viewer, ConversationID: convID.Hex(), Type: "audio", LimitRaw: "1", IncludeCountsRaw: "1",
	})
	if err != nil {
		t.Fatalf("page1: %v", err)
	}
	if !page1.HasMore || page1.NextCursor == nil || len(page1.Items) != 1 {
		t.Fatalf("page1=%+v", page1)
	}
	if page1.Counts == nil || page1.Counts.Audio != 2 {
		t.Fatalf("deleted should not count: %+v", page1.Counts)
	}

	page2, err := svc.ListConversationMedia(t.Context(), ListConversationMediaInput{
		UserID: viewer, ConversationID: convID.Hex(), Type: "audio",
		LimitRaw: "1", CursorRaw: *page1.NextCursor, IncludeCountsRaw: "0",
	})
	if err != nil {
		t.Fatalf("page2: %v", err)
	}
	if page2.HasMore || len(page2.Items) != 1 {
		t.Fatalf("page2=%+v", page2)
	}
	if page2.Items[0].MessageID == page1.Items[0].MessageID {
		t.Fatal("pagination did not advance")
	}
}

func TestExtractURLsFromContent(t *testing.T) {
	t.Parallel()
	got := extractURLsFromContent(`hi https://a.com/x, and https://a.com/x again http://b.co`)
	if len(got) != 2 || got[0] != "https://a.com/x" || got[1] != "http://b.co" {
		t.Fatalf("got=%v", got)
	}
}

func TestNormalizeGalleryType(t *testing.T) {
	t.Parallel()
	if _, err := normalizeGalleryType(""); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty: %v", err)
	}
	got, err := normalizeGalleryType(" Document ")
	if err != nil || got != "document" {
		t.Fatalf("got=%q err=%v", got, err)
	}
}

func TestSendDocumentMessageUsesDocumentCategory(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	peer := bson.NewObjectID()
	convID := bson.NewObjectID()
	mediaID := bson.NewObjectID()
	store := &fakeChatStore{
		conv: &model.Conversation{
			ID: convID, Type: model.ConversationTypePrivate,
			Participants: []bson.ObjectID{sender, peer},
		},
		friends: true,
	}
	media := &fakeMediaLookup{byID: map[string]*mediamodel.Media{
		mediaID.Hex(): {ID: mediaID, OwnerID: sender, Category: mediamodel.CategoryDocument, OriginalFilename: "cv.pdf", MIMEType: "application/pdf"},
	}}
	svc := newServiceWithDeps(store, media)

	got, err := svc.SendDocumentMessage(t.Context(), SendDocumentInput{
		SenderID: sender, ConversationID: convID.Hex(), MediaID: mediaID.Hex(),
	})
	if err != nil {
		t.Fatalf("SendDocumentMessage: %v", err)
	}
	if got.MessageType != model.MessageTypeDocument || got.MediaID == nil {
		t.Fatalf("got=%+v", got)
	}
	if store.saved == nil || store.saved.MessageType != model.MessageTypeDocument {
		t.Fatalf("saved=%+v", store.saved)
	}
}
