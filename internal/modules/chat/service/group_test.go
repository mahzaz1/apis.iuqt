package service

import (
	"errors"
	"testing"
	"time"

	"apis.iuqt/internal/modules/chat/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestNormalizeGroupNameAndDescription(t *testing.T) {
	t.Parallel()

	if _, err := normalizeGroupName("  "); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected invalid empty name, got %v", err)
	}
	name, err := normalizeGroupName("  Trip  ")
	if err != nil || name != "Trip" {
		t.Fatalf("unexpected name %q err=%v", name, err)
	}
	long := make([]rune, model.MaxGroupNameLength+1)
	for i := range long {
		long[i] = 'a'
	}
	if _, err := normalizeGroupName(string(long)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected name too long, got %v", err)
	}

	desc, err := normalizeGroupDescription("  hello  ")
	if err != nil || desc != "hello" {
		t.Fatalf("unexpected description %q err=%v", desc, err)
	}
}

func TestAuthorizeSendableConversationGroup(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	other := bson.NewObjectID()
	active := true
	inactive := false
	now := time.Now().UTC()
	conv := &model.Conversation{
		Type:         model.ConversationTypeGroup,
		Participants: []bson.ObjectID{sender, other},
		Members: []model.GroupMember{
			{UserID: sender, Role: model.GroupRoleAdmin, JoinedAt: now},
			{UserID: other, Role: model.GroupRoleMember, JoinedAt: now},
		},
		Active: &active,
	}
	if err := authorizeSendableConversation(conv, sender); err != nil {
		t.Fatalf("expected active member allowed, got %v", err)
	}
	if err := authorizeSendableConversation(conv, bson.NewObjectID()); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected forbidden for non-member, got %v", err)
	}
	conv.Active = &inactive
	if err := authorizeSendableConversation(conv, sender); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected forbidden for inactive group send, got %v", err)
	}
}

func TestSendTextMessageToGroup(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	member := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	active := true
	store := &fakeChatStore{
		conv: &model.Conversation{
			ID:           conversationID,
			Type:         model.ConversationTypeGroup,
			Participants: []bson.ObjectID{sender, member},
			Members: []model.GroupMember{
				{UserID: sender, Role: model.GroupRoleAdmin, JoinedAt: time.Now().UTC()},
				{UserID: member, Role: model.GroupRoleMember, JoinedAt: time.Now().UTC()},
			},
			Active: &active,
		},
	}
	svc := newServiceWithDeps(store, nil)
	got, err := svc.SendTextMessage(t.Context(), SendTextInput{
		SenderID:       sender,
		ConversationID: conversationID.Hex(),
		Content:        "hello group",
	})
	if err != nil {
		t.Fatalf("SendTextMessage: %v", err)
	}
	if got.ReceiverID != "" {
		t.Fatalf("group message must omit receiver_id, got %q", got.ReceiverID)
	}
	if store.saved == nil || !store.saved.ReceiverID.IsZero() {
		t.Fatal("expected group message saved without receiver_id")
	}
	if store.lastMessage.IsZero() {
		t.Fatal("expected last_message_at update")
	}
}

func TestCreateGroupRejectsInvalidName(t *testing.T) {
	t.Parallel()

	svc := &Service{}
	_, err := svc.CreateGroup(t.Context(), CreateGroupInput{
		CreatorID: bson.NewObjectID(),
		Name:      "  ",
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestCreateGroupRejectsCreatorInMemberIDs(t *testing.T) {
	t.Parallel()

	creator := bson.NewObjectID()
	svc := &Service{}
	_, err := svc.CreateGroup(t.Context(), CreateGroupInput{
		CreatorID: creator,
		Name:      "Trip",
		MemberIDs: []string{creator.Hex()},
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestLeaveGroupPromotesEarliestMember(t *testing.T) {
	t.Parallel()

	admin := bson.NewObjectID()
	early := bson.NewObjectID()
	late := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	active := true
	now := time.Now().UTC()
	store := &fakeChatStore{
		conv: &model.Conversation{
			ID:           conversationID,
			Type:         model.ConversationTypeGroup,
			Name:         "Trip",
			CreatedBy:    admin,
			Participants: []bson.ObjectID{admin, early, late},
			Members: []model.GroupMember{
				{UserID: admin, Role: model.GroupRoleAdmin, JoinedAt: now.Add(-3 * time.Hour)},
				{UserID: early, Role: model.GroupRoleMember, JoinedAt: now.Add(-2 * time.Hour)},
				{UserID: late, Role: model.GroupRoleMember, JoinedAt: now.Add(-1 * time.Hour)},
			},
			Active: &active,
		},
	}
	svc := newServiceWithDeps(store, nil)
	got, err := svc.LeaveGroup(t.Context(), LeaveGroupInput{
		ActorID:        admin,
		ConversationID: conversationID.Hex(),
	})
	if err != nil {
		t.Fatalf("LeaveGroup: %v", err)
	}
	// Soft-leave keeps all participants so the thread stays in the leaver's inbox.
	if len(got.Participants) != 3 {
		t.Fatalf("expected 3 participants after soft leave, got %d", len(got.Participants))
	}
	if got.CanMessage {
		t.Fatal("expected can_message false for leaver")
	}
	foundAdmin := false
	for _, m := range got.Members {
		if m.UserID == admin.Hex() && m.LeftAt == nil {
			t.Fatal("expected admin marked left")
		}
		if m.UserID == early.Hex() && m.Role == model.GroupRoleAdmin && m.LeftAt == nil {
			foundAdmin = true
		}
		if m.UserID == late.Hex() && m.Role == model.GroupRoleAdmin {
			t.Fatal("later member should not be auto-promoted")
		}
	}
	if !foundAdmin {
		t.Fatal("expected earliest remaining member promoted to admin")
	}
}

func TestJoinGroupOpenToAnyUser(t *testing.T) {
	t.Parallel()

	admin := bson.NewObjectID()
	joiner := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	active := true
	now := time.Now().UTC()
	store := &fakeChatStore{
		conv: &model.Conversation{
			ID:           conversationID,
			Type:         model.ConversationTypeGroup,
			Name:         "Open",
			CreatedBy:    admin,
			Participants: []bson.ObjectID{admin},
			Members: []model.GroupMember{
				{UserID: admin, Role: model.GroupRoleAdmin, JoinedAt: now},
			},
			Active: &active,
		},
	}
	svc := newServiceWithDeps(store, nil)
	got, err := svc.JoinGroup(t.Context(), joiner, conversationID.Hex())
	if err != nil {
		t.Fatalf("JoinGroup: %v", err)
	}
	if !got.CanMessage || got.MyRole != model.GroupRoleMember {
		t.Fatalf("expected joiner as active member, got can_message=%v role=%q", got.CanMessage, got.MyRole)
	}
	found := false
	for _, m := range got.Members {
		if m.UserID == joiner.Hex() && m.LeftAt == nil {
			found = true
		}
	}
	if !found {
		t.Fatal("expected joiner in members")
	}

	// Idempotent when already a member.
	again, err := svc.JoinGroup(t.Context(), joiner, conversationID.Hex())
	if err != nil {
		t.Fatalf("JoinGroup idempotent: %v", err)
	}
	if !again.CanMessage {
		t.Fatal("expected still can_message after re-join")
	}
}

func TestJoinGroupRestoresSoftLeftMember(t *testing.T) {
	t.Parallel()

	admin := bson.NewObjectID()
	leaver := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	active := true
	leftAt := time.Now().UTC()
	store := &fakeChatStore{
		conv: &model.Conversation{
			ID:           conversationID,
			Type:         model.ConversationTypeGroup,
			Name:         "Open",
			CreatedBy:    admin,
			Participants: []bson.ObjectID{admin, leaver},
			Members: []model.GroupMember{
				{UserID: admin, Role: model.GroupRoleAdmin, JoinedAt: leftAt.Add(-time.Hour)},
				{UserID: leaver, Role: model.GroupRoleMember, JoinedAt: leftAt.Add(-time.Hour), LeftAt: &leftAt},
			},
			Active: &active,
		},
	}
	svc := newServiceWithDeps(store, nil)
	got, err := svc.JoinGroup(t.Context(), leaver, conversationID.Hex())
	if err != nil {
		t.Fatalf("JoinGroup restore: %v", err)
	}
	if !got.CanMessage {
		t.Fatal("expected can_message after rejoin")
	}
	for _, m := range got.Members {
		if m.UserID == leaver.Hex() && m.LeftAt != nil {
			t.Fatal("expected left_at cleared")
		}
	}
}

func TestJoinGroupRejectsInactiveGroup(t *testing.T) {
	t.Parallel()

	admin := bson.NewObjectID()
	joiner := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	inactive := false
	store := &fakeChatStore{
		conv: &model.Conversation{
			ID:           conversationID,
			Type:         model.ConversationTypeGroup,
			Name:         "Dead",
			CreatedBy:    admin,
			Participants: []bson.ObjectID{admin},
			Members: []model.GroupMember{
				{UserID: admin, Role: model.GroupRoleAdmin, JoinedAt: time.Now().UTC(), LeftAt: &time.Time{}},
			},
			Active: &inactive,
		},
	}
	svc := newServiceWithDeps(store, nil)
	_, err := svc.JoinGroup(t.Context(), joiner, conversationID.Hex())
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected forbidden for inactive group, got %v", err)
	}
}

func TestGetGroupAllowsAnyAuthUserForActiveGroup(t *testing.T) {
	t.Parallel()

	admin := bson.NewObjectID()
	outsider := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	active := true
	store := &fakeChatStore{
		conv: &model.Conversation{
			ID:           conversationID,
			Type:         model.ConversationTypeGroup,
			Name:         "Public",
			CreatedBy:    admin,
			Participants: []bson.ObjectID{admin},
			Members: []model.GroupMember{
				{UserID: admin, Role: model.GroupRoleAdmin, JoinedAt: time.Now().UTC()},
			},
			Active: &active,
		},
	}
	svc := newServiceWithDeps(store, nil)
	got, err := svc.GetGroup(t.Context(), outsider, conversationID.Hex())
	if err != nil {
		t.Fatalf("GetGroup for outsider: %v", err)
	}
	if got.Name != "Public" {
		t.Fatalf("unexpected name %q", got.Name)
	}
	if got.CanMessage {
		t.Fatal("outsider should not can_message before join")
	}
}

func TestLeaveGroupIdempotentWhenAlreadyLeft(t *testing.T) {
	t.Parallel()

	admin := bson.NewObjectID()
	leaver := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	active := true
	leftAt := time.Now().UTC()
	store := &fakeChatStore{
		conv: &model.Conversation{
			ID:           conversationID,
			Type:         model.ConversationTypeGroup,
			Name:         "Trip",
			CreatedBy:    admin,
			Participants: []bson.ObjectID{admin, leaver},
			Members: []model.GroupMember{
				{UserID: admin, Role: model.GroupRoleAdmin, JoinedAt: leftAt.Add(-time.Hour)},
				{UserID: leaver, Role: model.GroupRoleMember, JoinedAt: leftAt.Add(-time.Hour), LeftAt: &leftAt},
			},
			Active: &active,
		},
	}
	svc := newServiceWithDeps(store, nil)
	got, err := svc.LeaveGroup(t.Context(), LeaveGroupInput{
		ActorID:        leaver,
		ConversationID: conversationID.Hex(),
	})
	if err != nil {
		t.Fatalf("LeaveGroup should be idempotent, got %v", err)
	}
	if got.CanMessage {
		t.Fatal("expected can_message false for already-left member")
	}
}

func TestAuthorizeSendableConversationRejectsLeftMember(t *testing.T) {
	t.Parallel()

	leftUser := bson.NewObjectID()
	activeUser := bson.NewObjectID()
	active := true
	leftAt := time.Now().UTC()
	conv := &model.Conversation{
		Type:         model.ConversationTypeGroup,
		Participants: []bson.ObjectID{leftUser, activeUser},
		Members: []model.GroupMember{
			{UserID: leftUser, Role: model.GroupRoleMember, JoinedAt: leftAt.Add(-time.Hour), LeftAt: &leftAt},
			{UserID: activeUser, Role: model.GroupRoleAdmin, JoinedAt: leftAt.Add(-time.Hour)},
		},
		Active: &active,
	}
	if err := authorizeSendableConversation(conv, leftUser); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected forbidden for left member, got %v", err)
	}
	if err := authorizeSendableConversation(conv, activeUser); err != nil {
		t.Fatalf("expected active member allowed, got %v", err)
	}
	if err := authorizeConversationAccess(conv, leftUser); err != nil {
		t.Fatalf("expected history access for left member, got %v", err)
	}
}

func TestValidateGroupMessagesForRead(t *testing.T) {
	t.Parallel()

	reader := bson.NewObjectID()
	sender := bson.NewObjectID()
	conversationID := bson.NewObjectID()
	msgs := []model.Message{{
		ID:             bson.NewObjectID(),
		ConversationID: conversationID,
		SenderID:       sender,
		Status:         model.MessageStatusSent,
	}}
	ids, err := validateGroupMessagesForRead(reader, conversationID, msgs)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(ids) != 1 || ids[0] != sender.Hex() {
		t.Fatalf("unexpected sender ids: %+v", ids)
	}

	_, err = validateGroupMessagesForRead(sender, conversationID, msgs)
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected forbidden marking own message, got %v", err)
	}
}

func TestConversationGroupHelpers(t *testing.T) {
	t.Parallel()

	admin := bson.NewObjectID()
	member := bson.NewObjectID()
	active := true
	conv := &model.Conversation{
		Type: model.ConversationTypeGroup,
		Members: []model.GroupMember{
			{UserID: admin, Role: model.GroupRoleAdmin},
			{UserID: member, Role: model.GroupRoleMember},
		},
		Active: &active,
	}
	if !conv.IsAdmin(admin) || conv.IsAdmin(member) {
		t.Fatal("admin role detection failed")
	}
	if !conv.IsActive() {
		t.Fatal("expected active group")
	}
	inactive := false
	conv.Active = &inactive
	if conv.IsActive() {
		t.Fatal("expected inactive group")
	}
}

func TestPersonalizeForViewer(t *testing.T) {
	t.Parallel()

	admin := bson.NewObjectID().Hex()
	member := bson.NewObjectID().Hex()
	left := bson.NewObjectID().Hex()
	leftAt := time.Now().UTC()
	group := &GroupResponse{
		ID:         bson.NewObjectID().Hex(),
		Active:     true,
		MyRole:     "admin",
		CanMessage: true,
		Members: []GroupMemberResponse{
			{UserID: admin, Role: model.GroupRoleAdmin},
			{UserID: member, Role: model.GroupRoleMember},
			{UserID: left, Role: model.GroupRoleMember, LeftAt: &leftAt},
		},
		ActorID:        admin,
		ChangedUserIDs: []string{member},
	}

	asAdmin := group.PersonalizeForViewer(admin)
	if asAdmin.MyRole != model.GroupRoleAdmin || !asAdmin.CanMessage {
		t.Fatalf("admin view: %+v", asAdmin)
	}
	asMember := group.PersonalizeForViewer(member)
	if asMember.MyRole != model.GroupRoleMember || !asMember.CanMessage {
		t.Fatalf("member view: %+v", asMember)
	}
	asLeft := group.PersonalizeForViewer(left)
	if asLeft.MyRole != "" || asLeft.CanMessage {
		t.Fatalf("left view should be locked: %+v", asLeft)
	}
	if asLeft.ActorID != admin || len(asLeft.ChangedUserIDs) != 1 {
		t.Fatalf("event metadata should remain: %+v", asLeft)
	}
}
