package service

import (
	"errors"
	"testing"
	"time"

	"apis.iuqt/internal/modules/chat/model"
	mediamodel "apis.iuqt/internal/modules/media/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSendAudioMessageSuccess(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	receiver := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	mediaID := bson.NewObjectID()
	duration := 18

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
			Category: mediamodel.CategoryAudio,
		},
	}}

	svc := newServiceWithDeps(store, media)
	got, err := svc.SendAudioMessage(t.Context(), SendAudioInput{
		SenderID:        sender,
		ConversationID:  conversationID.Hex(),
		MediaID:         mediaID.Hex(),
		DurationSeconds: &duration,
	})
	if err != nil {
		t.Fatalf("SendAudioMessage: %v", err)
	}
	if got.MessageType != model.MessageTypeAudio || got.MediaID == nil || *got.MediaID != mediaID.Hex() {
		t.Fatalf("unexpected response: %+v", got)
	}
	if got.DurationSeconds == nil || *got.DurationSeconds != 18 {
		t.Fatalf("duration: %+v", got.DurationSeconds)
	}
	if got.URL == nil || *got.URL != "/api/v1/media/"+mediaID.Hex() {
		t.Fatalf("url: %+v", got.URL)
	}
	if store.saved == nil || store.saved.MessageType != model.MessageTypeAudio {
		t.Fatalf("saved: %+v", store.saved)
	}
}

func TestSendAudioMessageWithoutDuration(t *testing.T) {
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
	svc := newServiceWithDeps(store, &fakeMediaLookup{byID: map[string]*mediamodel.Media{
		mediaID.Hex(): {ID: mediaID, OwnerID: sender, Category: mediamodel.CategoryAudio},
	}})

	got, err := svc.SendAudioMessage(t.Context(), SendAudioInput{
		SenderID:       sender,
		ConversationID: conversationID.Hex(),
		MediaID:        mediaID.Hex(),
	})
	if err != nil {
		t.Fatalf("SendAudioMessage: %v", err)
	}
	if got.DurationSeconds != nil {
		t.Fatalf("expected nil duration, got %+v", got.DurationSeconds)
	}
}

func TestSendAudioMessageRejectsForeignMedia(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	mediaID := bson.NewObjectID()
	svc := newServiceWithDeps(&fakeChatStore{}, &fakeMediaLookup{byID: map[string]*mediamodel.Media{
		mediaID.Hex(): {ID: mediaID, OwnerID: bson.NewObjectID(), Category: mediamodel.CategoryAudio},
	}})

	_, err := svc.SendAudioMessage(t.Context(), SendAudioInput{
		SenderID:       sender,
		ConversationID: bson.NewObjectID().Hex(),
		MediaID:        mediaID.Hex(),
	})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestSendAudioMessageRejectsNonAudioMedia(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	cases := []string{mediamodel.CategoryImage, mediamodel.CategoryVideo}
	for _, category := range cases {
		category := category
		t.Run(category, func(t *testing.T) {
			t.Parallel()
			mediaID := bson.NewObjectID()
			svc := newServiceWithDeps(&fakeChatStore{}, &fakeMediaLookup{byID: map[string]*mediamodel.Media{
				mediaID.Hex(): {ID: mediaID, OwnerID: sender, Category: category},
			}})
			_, err := svc.SendAudioMessage(t.Context(), SendAudioInput{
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

func TestSendAudioMessageRejectsNonParticipant(t *testing.T) {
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
		mediaID.Hex(): {ID: mediaID, OwnerID: sender, Category: mediamodel.CategoryAudio},
	}})

	_, err := svc.SendAudioMessage(t.Context(), SendAudioInput{
		SenderID:       sender,
		ConversationID: conversationID.Hex(),
		MediaID:        mediaID.Hex(),
	})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestNormalizeDurationSeconds(t *testing.T) {
	t.Parallel()

	if got, err := normalizeDurationSeconds(model.MessageTypeAudio, nil); err != nil || got != nil {
		t.Fatalf("nil duration: got=%v err=%v", got, err)
	}

	ok := 18
	got, err := normalizeDurationSeconds(model.MessageTypeAudio, &ok)
	if err != nil || got == nil || *got != 18 {
		t.Fatalf("valid duration: got=%v err=%v", got, err)
	}

	bad := 0
	if _, err := normalizeDurationSeconds(model.MessageTypeAudio, &bad); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("zero duration: %v", err)
	}
	bad = maxAudioDurationSeconds + 1
	if _, err := normalizeDurationSeconds(model.MessageTypeAudio, &bad); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("too long: %v", err)
	}
	if _, err := normalizeDurationSeconds(model.MessageTypeImage, &ok); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("duration on image: %v", err)
	}
}

func TestAudioHistoryAndListIncludeDuration(t *testing.T) {
	t.Parallel()

	mediaID := bson.NewObjectID()
	duration := 12
	msg := model.Message{
		ID:              bson.NewObjectID(),
		ConversationID:  bson.NewObjectID(),
		SenderID:        bson.NewObjectID(),
		ReceiverID:      bson.NewObjectID(),
		MessageType:     model.MessageTypeAudio,
		MediaID:         &mediaID,
		DurationSeconds: &duration,
		Status:          model.MessageStatusSent,
		CreatedAt:       time.Now().UTC(),
	}

	item := toHistoryMessageItem(msg)
	if item.MediaID == nil || item.DurationSeconds == nil || *item.DurationSeconds != 12 {
		t.Fatalf("history: %+v", item)
	}
	summary := toLastMessageSummary(&msg)
	if summary == nil || summary.DurationSeconds == nil || summary.MessageType != model.MessageTypeAudio {
		t.Fatalf("summary: %+v", summary)
	}

	page := buildMessageHistoryPage([]model.Message{msg}, 20)
	if len(page.Items) != 1 || page.Items[0].URL == nil {
		t.Fatalf("offline history page: %+v", page.Items)
	}
}
