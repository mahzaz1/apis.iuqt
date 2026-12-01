package service

import (
	"errors"
	"strings"
	"testing"
	"time"

	"apis.iuqt/internal/modules/chat/model"
	mediamodel "apis.iuqt/internal/modules/media/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// End-to-end style consistency check across text/image/video/audio send shapes,
// history/list projections, and participant-style media access assumptions.
func TestMediaMessageTypesConsistentLifecycle(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	receiver := bson.NewObjectID()
	stranger := bson.NewObjectID()
	conversationID := bson.NewObjectID()

	imageID := bson.NewObjectID()
	videoID := bson.NewObjectID()
	audioID := bson.NewObjectID()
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
		imageID.Hex(): {ID: imageID, OwnerID: sender, Category: mediamodel.CategoryImage},
		videoID.Hex(): {ID: videoID, OwnerID: sender, Category: mediamodel.CategoryVideo},
		audioID.Hex(): {ID: audioID, OwnerID: sender, Category: mediamodel.CategoryAudio},
	}}
	svc := newServiceWithDeps(store, media)

	cases := []struct {
		name     string
		send     func() (*MessageResponse, error)
		wantType string
		mediaID  bson.ObjectID
		duration *int
	}{
		{
			name: "image",
			send: func() (*MessageResponse, error) {
				return svc.SendImageMessage(t.Context(), SendImageInput{
					SenderID: sender, ConversationID: conversationID.Hex(), MediaID: imageID.Hex(),
				})
			},
			wantType: model.MessageTypeImage,
			mediaID:  imageID,
		},
		{
			name: "video",
			send: func() (*MessageResponse, error) {
				return svc.SendVideoMessage(t.Context(), SendVideoInput{
					SenderID: sender, ConversationID: conversationID.Hex(), MediaID: videoID.Hex(),
				})
			},
			wantType: model.MessageTypeVideo,
			mediaID:  videoID,
		},
		{
			name: "audio",
			send: func() (*MessageResponse, error) {
				return svc.SendAudioMessage(t.Context(), SendAudioInput{
					SenderID: sender, ConversationID: conversationID.Hex(), MediaID: audioID.Hex(), DurationSeconds: &duration,
				})
			},
			wantType: model.MessageTypeAudio,
			mediaID:  audioID,
			duration: &duration,
		},
	}

	var saved []model.Message
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.send()
			if err != nil {
				t.Fatalf("send: %v", err)
			}
			if got.MessageType != tc.wantType {
				t.Fatalf("type=%q", got.MessageType)
			}
			if got.SenderID != sender.Hex() || got.ReceiverID != receiver.Hex() {
				t.Fatalf("participants: %+v", got)
			}
			if got.MediaID == nil || *got.MediaID != tc.mediaID.Hex() {
				t.Fatalf("media_id: %+v", got.MediaID)
			}
			if got.URL == nil || *got.URL != "/api/v1/media/"+tc.mediaID.Hex() {
				t.Fatalf("url: %+v", got.URL)
			}
			if got.URL != nil && strings.Contains(*got.URL, "uploads") {
				t.Fatalf("url leaked filesystem path: %q", *got.URL)
			}
			if tc.duration != nil {
				if got.DurationSeconds == nil || *got.DurationSeconds != *tc.duration {
					t.Fatalf("duration: %+v", got.DurationSeconds)
				}
			} else if got.DurationSeconds != nil {
				t.Fatalf("unexpected duration: %+v", got.DurationSeconds)
			}

			mediaRef := tc.mediaID
			msg := model.Message{
				ID:              bson.ObjectID{},
				ConversationID:  conversationID,
				SenderID:        sender,
				ReceiverID:      receiver,
				MessageType:     tc.wantType,
				MediaID:         &mediaRef,
				DurationSeconds: cloneIntPtr(tc.duration),
				Status:          model.MessageStatusSent,
				CreatedAt:       time.Now().UTC(),
			}
			if store.saved != nil {
				msg.ID = store.saved.ID
				msg.CreatedAt = store.saved.CreatedAt
			} else {
				msg.ID = bson.NewObjectID()
			}
			saved = append(saved, msg)

			item := toHistoryMessageItem(msg)
			if item.MessageType != tc.wantType || item.MediaID == nil || item.URL == nil {
				t.Fatalf("history item: %+v", item)
			}
			summary := toLastMessageSummary(&msg)
			if summary == nil || summary.MessageType != tc.wantType || summary.MediaID == nil {
				t.Fatalf("list summary: %+v", summary)
			}

			// Shared-access rule used by media OpenForUser: sender/receiver of a
			// persisted media message may retrieve; stranger may not.
			if !isSharedMediaParticipant(sender, msg) || !isSharedMediaParticipant(receiver, msg) {
				t.Fatal("participants should have shared media access")
			}
			if isSharedMediaParticipant(stranger, msg) {
				t.Fatal("stranger must not have shared media access")
			}
		})
	}

	// Cross-type rejection: cannot send image media as video/audio, etc.
	_, err := svc.SendVideoMessage(t.Context(), SendVideoInput{
		SenderID: sender, ConversationID: conversationID.Hex(), MediaID: imageID.Hex(),
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("image as video: %v", err)
	}
	_, err = svc.SendAudioMessage(t.Context(), SendAudioInput{
		SenderID: sender, ConversationID: conversationID.Hex(), MediaID: videoID.Hex(),
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("video as audio: %v", err)
	}
	_, err = svc.SendImageMessage(t.Context(), SendImageInput{
		SenderID: sender, ConversationID: conversationID.Hex(), MediaID: audioID.Hex(),
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("audio as image: %v", err)
	}

	// Offline sync page still carries media references for all types.
	page := buildMessageHistoryPage(saved, 20)
	if len(page.Items) != 3 {
		t.Fatalf("history page len=%d", len(page.Items))
	}
	for _, item := range page.Items {
		if item.MediaID == nil || item.URL == nil || item.Cursor == "" {
			t.Fatalf("offline history incomplete: %+v", item)
		}
	}

	// Text message shape remains free of media fields.
	text := toMessageResponse(&model.Message{
		ID:             bson.NewObjectID(),
		ConversationID: conversationID,
		SenderID:       sender,
		ReceiverID:     receiver,
		MessageType:    model.MessageTypeText,
		Content:        "hello",
		Status:         model.MessageStatusSent,
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	})
	if text.MediaID != nil || text.URL != nil || text.DurationSeconds != nil {
		t.Fatalf("text response leaked media fields: %+v", text)
	}
}

func isSharedMediaParticipant(userID bson.ObjectID, msg model.Message) bool {
	if msg.MediaID == nil {
		return false
	}
	return msg.SenderID == userID || msg.ReceiverID == userID
}
