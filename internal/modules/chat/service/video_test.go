package service

import (
	"errors"
	"testing"
	"time"

	"apis.iuqt/internal/modules/chat/model"
	mediamodel "apis.iuqt/internal/modules/media/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSendVideoMessageSuccess(t *testing.T) {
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
			Category: mediamodel.CategoryVideo,
		},
	}}

	svc := newServiceWithDeps(store, media)
	got, err := svc.SendVideoMessage(t.Context(), SendVideoInput{
		SenderID:       sender,
		ConversationID: conversationID.Hex(),
		MediaID:        mediaID.Hex(),
	})
	if err != nil {
		t.Fatalf("SendVideoMessage: %v", err)
	}
	if got.MessageType != model.MessageTypeVideo || got.MediaID == nil || *got.MediaID != mediaID.Hex() {
		t.Fatalf("unexpected response: %+v", got)
	}
	if got.URL == nil || *got.URL != "/api/v1/media/"+mediaID.Hex() {
		t.Fatalf("unexpected url: %+v", got.URL)
	}
	if store.saved == nil || store.saved.MessageType != model.MessageTypeVideo {
		t.Fatalf("saved message: %+v", store.saved)
	}
}

func TestSendVideoMessageRejectsForeignMedia(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	mediaID := bson.NewObjectID()
	svc := newServiceWithDeps(&fakeChatStore{}, &fakeMediaLookup{byID: map[string]*mediamodel.Media{
		mediaID.Hex(): {ID: mediaID, OwnerID: bson.NewObjectID(), Category: mediamodel.CategoryVideo},
	}})

	_, err := svc.SendVideoMessage(t.Context(), SendVideoInput{
		SenderID:       sender,
		ConversationID: bson.NewObjectID().Hex(),
		MediaID:        mediaID.Hex(),
	})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestSendVideoMessageRejectsNonVideoMedia(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	cases := []string{mediamodel.CategoryImage, mediamodel.CategoryAudio}
	for _, category := range cases {
		category := category
		t.Run(category, func(t *testing.T) {
			t.Parallel()
			mediaID := bson.NewObjectID()
			svc := newServiceWithDeps(&fakeChatStore{}, &fakeMediaLookup{byID: map[string]*mediamodel.Media{
				mediaID.Hex(): {ID: mediaID, OwnerID: sender, Category: category},
			}})
			_, err := svc.SendVideoMessage(t.Context(), SendVideoInput{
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

func TestSendVideoMessageRejectsNonParticipant(t *testing.T) {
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
		mediaID.Hex(): {ID: mediaID, OwnerID: sender, Category: mediamodel.CategoryVideo},
	}})

	_, err := svc.SendVideoMessage(t.Context(), SendVideoInput{
		SenderID:       sender,
		ConversationID: conversationID.Hex(),
		MediaID:        mediaID.Hex(),
	})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestVideoHistoryAndListIncludeMediaID(t *testing.T) {
	t.Parallel()

	mediaID := bson.NewObjectID()
	msg := model.Message{
		ID:             bson.NewObjectID(),
		ConversationID: bson.NewObjectID(),
		SenderID:       bson.NewObjectID(),
		ReceiverID:     bson.NewObjectID(),
		MessageType:    model.MessageTypeVideo,
		MediaID:        &mediaID,
		Status:         model.MessageStatusSent,
		CreatedAt:      time.Now().UTC(),
	}

	item := toHistoryMessageItem(msg)
	if item.MediaID == nil || *item.MediaID != mediaID.Hex() || item.MessageType != model.MessageTypeVideo {
		t.Fatalf("history item: %+v", item)
	}
	summary := toLastMessageSummary(&msg)
	if summary == nil || summary.MediaID == nil || summary.MessageType != model.MessageTypeVideo {
		t.Fatalf("list summary: %+v", summary)
	}
}
