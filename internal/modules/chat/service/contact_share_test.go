package service

import (
	"context"
	"errors"
	"testing"
	"time"

	authmodel "apis.iuqt/internal/modules/auth/model"
	"apis.iuqt/internal/modules/chat/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type fakeUserLookup struct {
	byID map[string]*authmodel.User
}

func (f *fakeUserLookup) FindByID(ctx context.Context, id bson.ObjectID) (*authmodel.User, error) {
	if f == nil || f.byID == nil {
		return nil, nil
	}
	return f.byID[id.Hex()], nil
}

func (f *fakeUserLookup) FindByIDs(ctx context.Context, ids []bson.ObjectID) ([]*authmodel.User, error) {
	out := make([]*authmodel.User, 0, len(ids))
	for _, id := range ids {
		if u, err := f.FindByID(ctx, id); err != nil {
			return nil, err
		} else if u != nil {
			out = append(out, u)
		}
	}
	return out, nil
}

func TestShareContactToConversation(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	contactID := bson.NewObjectID()
	peer := bson.NewObjectID()
	convID := bson.NewObjectID()
	display := "Ada Lovelace"
	username := "ada"

	conv := &model.Conversation{
		ID:           convID,
		Type:         model.ConversationTypePrivate,
		Participants: []bson.ObjectID{sender, peer},
	}
	store := &forwardMultiConvStore{
		forwardChatStore: forwardChatStore{
			deleteChatStore: deleteChatStore{
				fakeChatStore: fakeChatStore{
					conv:    conv,
					friends: true,
				},
			},
		},
		byID: map[string]*model.Conversation{
			convID.Hex(): conv,
		},
	}
	users := &fakeUserLookup{
		byID: map[string]*authmodel.User{
			contactID.Hex(): {
				ID:          contactID,
				Username:    username,
				DisplayName: display,
			},
		},
	}
	svc := &Service{chat: store, users: users}

	result, err := svc.ShareContact(t.Context(), ShareContactInput{
		SenderID:              sender,
		ContactUserID:         contactID.Hex(),
		TargetConversationIDs: []string{convID.Hex()},
	})
	if err != nil {
		t.Fatalf("ShareContact: %v", err)
	}
	if len(result.Targets) != 1 || len(result.Targets[0].Messages) != 1 {
		t.Fatalf("unexpected targets: %+v", result.Targets)
	}
	msg := result.Targets[0].Messages[0]
	if msg.MessageType != model.MessageTypeContact {
		t.Fatalf("type=%q", msg.MessageType)
	}
	if msg.SharedContact == nil || msg.SharedContact.UserID != contactID.Hex() {
		t.Fatalf("shared_contact=%+v", msg.SharedContact)
	}
	if msg.SharedContact.DisplayName == nil || *msg.SharedContact.DisplayName != display {
		t.Fatalf("display_name=%v", msg.SharedContact.DisplayName)
	}
	if !msg.SharedContact.IsFriend {
		t.Fatal("sender should see is_friend=true for shareable friend contact")
	}
	if store.saved == nil || store.saved.SharedContact == nil {
		t.Fatal("expected saved contact message")
	}
}

func TestShareContactRejectsNonFriend(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	contactID := bson.NewObjectID()
	convID := bson.NewObjectID()
	conv := &model.Conversation{
		ID:           convID,
		Type:         model.ConversationTypePrivate,
		Participants: []bson.ObjectID{sender, bson.NewObjectID()},
	}
	store := &fakeChatStore{conv: conv, friends: false}
	users := &fakeUserLookup{
		byID: map[string]*authmodel.User{
			contactID.Hex(): {ID: contactID},
		},
	}
	svc := &Service{chat: store, users: users}

	_, err := svc.ShareContact(t.Context(), ShareContactInput{
		SenderID:              sender,
		ContactUserID:         contactID.Hex(),
		TargetConversationIDs: []string{convID.Hex()},
	})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("err=%v want ErrForbidden", err)
	}
}

func TestShareContactAllowsOwnCard(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	peer := bson.NewObjectID()
	convID := bson.NewObjectID()
	name := "Me"
	conv := &model.Conversation{
		ID:           convID,
		Type:         model.ConversationTypePrivate,
		Participants: []bson.ObjectID{sender, peer},
	}
	store := &forwardMultiConvStore{
		forwardChatStore: forwardChatStore{
			deleteChatStore: deleteChatStore{
				fakeChatStore: fakeChatStore{conv: conv, friends: true},
			},
		},
		byID: map[string]*model.Conversation{convID.Hex(): conv},
	}
	users := &fakeUserLookup{
		byID: map[string]*authmodel.User{
			sender.Hex(): {ID: sender, DisplayName: name},
		},
	}
	svc := &Service{chat: store, users: users}

	result, err := svc.ShareContact(t.Context(), ShareContactInput{
		SenderID:              sender,
		ContactUserID:         sender.Hex(),
		TargetConversationIDs: []string{convID.Hex()},
	})
	if err != nil {
		t.Fatalf("ShareContact own card: %v", err)
	}
	if result.Targets[0].Messages[0].SharedContact.UserID != sender.Hex() {
		t.Fatal("expected own contact card")
	}
}

func TestForwardContactMessageCopiesSharedContact(t *testing.T) {
	t.Parallel()

	userA := bson.NewObjectID()
	userB := bson.NewObjectID()
	userC := bson.NewObjectID()
	contactID := bson.NewObjectID()
	sourceID := bson.NewObjectID()
	targetID := bson.NewObjectID()
	msgID := bson.NewObjectID()
	now := time.Now().UTC()
	display := "Contact Person"

	source := &model.Conversation{
		ID: sourceID, Type: model.ConversationTypePrivate,
		Participants: []bson.ObjectID{userA, userB},
	}
	target := &model.Conversation{
		ID: targetID, Type: model.ConversationTypePrivate,
		Participants: []bson.ObjectID{userA, userC},
	}
	finder := &forwardMultiConvStore{
		forwardChatStore: forwardChatStore{
			deleteChatStore: deleteChatStore{
				fakeChatStore: fakeChatStore{conv: source, friends: true},
				messages: []model.Message{{
					ID: msgID, ConversationID: sourceID, SenderID: userA, ReceiverID: userB,
					MessageType: model.MessageTypeContact,
					SharedContact: &model.SharedContact{
						UserID:      contactID,
						DisplayName: &display,
					},
					Status: model.MessageStatusSent, CreatedAt: now, UpdatedAt: now,
				}},
			},
		},
		byID: map[string]*model.Conversation{
			sourceID.Hex(): source,
			targetID.Hex(): target,
		},
	}
	svc := newServiceWithDeps(finder, nil)

	result, err := svc.ForwardMessages(t.Context(), ForwardMessagesInput{
		UserID:                userA,
		SourceConversationID:  sourceID.Hex(),
		MessageIDs:            []string{msgID.Hex()},
		TargetConversationIDs: []string{targetID.Hex()},
	})
	if err != nil {
		t.Fatalf("ForwardMessages: %v", err)
	}
	got := result.Targets[0].Messages[0]
	if !got.Forwarded || got.MessageType != model.MessageTypeContact {
		t.Fatalf("got=%+v", got)
	}
	if got.SharedContact == nil || got.SharedContact.UserID != contactID.Hex() {
		t.Fatalf("shared_contact=%+v", got.SharedContact)
	}
}

func TestContactPreviewLabel(t *testing.T) {
	t.Parallel()
	if got := contactPreviewLabel(nil); got != "Contact" {
		t.Fatalf("nil=%q", got)
	}
	name := "Ada"
	user := "ada"
	if got := contactPreviewLabel(&model.SharedContact{DisplayName: &name}); got != "Contact: Ada" {
		t.Fatalf("display=%q", got)
	}
	if got := contactPreviewLabel(&model.SharedContact{Username: &user}); got != "Contact: @ada" {
		t.Fatalf("user=%q", got)
	}
}
