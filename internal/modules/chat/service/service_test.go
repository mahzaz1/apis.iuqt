package service

import (
	"errors"
	"strings"
	"testing"
	"time"

	authmodel "apis.iuqt/internal/modules/auth/model"
	"apis.iuqt/internal/modules/chat/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSendTextMessageRejectsInvalidConversationID(t *testing.T) {
	t.Parallel()

	svc := &Service{}
	_, err := svc.SendTextMessage(t.Context(), SendTextInput{
		SenderID:       bson.NewObjectID(),
		ConversationID: "not-an-object-id",
		Content:        "Hello",
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestSendTextMessageRejectsEmptyContent(t *testing.T) {
	t.Parallel()

	svc := &Service{}
	_, err := svc.SendTextMessage(t.Context(), SendTextInput{
		SenderID:       bson.NewObjectID(),
		ConversationID: bson.NewObjectID().Hex(),
		Content:        "   ",
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestSendTextMessageRejectsTooLongContent(t *testing.T) {
	t.Parallel()

	svc := &Service{}
	_, err := svc.SendTextMessage(t.Context(), SendTextInput{
		SenderID:       bson.NewObjectID(),
		ConversationID: bson.NewObjectID().Hex(),
		Content:        strings.Repeat("a", maxMessageContentLength+1),
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestNormalizeMessageContent(t *testing.T) {
	t.Parallel()

	got, err := normalizeMessageContent("  hello  ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "hello" {
		t.Fatalf("got %q", got)
	}
}

func TestOtherParticipant(t *testing.T) {
	t.Parallel()

	sender := bson.NewObjectID()
	receiver := bson.NewObjectID()
	got, ok := otherParticipant([]bson.ObjectID{sender, receiver}, sender)
	if !ok || got != receiver {
		t.Fatalf("expected receiver, got %v ok=%v", got, ok)
	}

	_, ok = otherParticipant([]bson.ObjectID{receiver, bson.NewObjectID()}, sender)
	if ok {
		t.Fatal("expected non-participant to fail")
	}
}

func TestParsePagination(t *testing.T) {
	t.Parallel()

	limit, offset, err := parsePagination("", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if limit != defaultConversationsLimit || offset != 0 {
		t.Fatalf("got limit=%d offset=%d", limit, offset)
	}

	limit, offset, err = parsePagination("50", "10")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if limit != 50 || offset != 10 {
		t.Fatalf("got limit=%d offset=%d", limit, offset)
	}

	limit, _, err = parsePagination("999", "0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if limit != maxConversationsLimit {
		t.Fatalf("expected capped limit %d, got %d", maxConversationsLimit, limit)
	}

	if _, _, err := parsePagination("0", "0"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for limit=0, got %v", err)
	}
	if _, _, err := parsePagination("10", "-1"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for negative offset, got %v", err)
	}
}

func TestToMessageSenderIncludesNameAndImage(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()
	missing := toMessageSender(id, nil)
	if missing.UserID != id.Hex() || missing.Username != nil || missing.DisplayName != nil || missing.ProfileImage != nil {
		t.Fatalf("unexpected empty sender: %+v", missing)
	}

	user := &authmodel.User{
		ID:           id,
		Username:     "alice",
		DisplayName:  "Alice",
		ProfileImage: "https://cdn.example/a.jpg",
	}
	got := toMessageSender(id, user)
	if got.Username == nil || *got.Username != "alice" {
		t.Fatalf("username: %+v", got.Username)
	}
	if got.DisplayName == nil || *got.DisplayName != "Alice" {
		t.Fatalf("display_name: %+v", got.DisplayName)
	}
	if got.ProfileImage == nil || *got.ProfileImage != "https://cdn.example/a.jpg" {
		t.Fatalf("profile_image: %+v", got.ProfileImage)
	}
}

func TestToPublicParticipantHandlesMissingUser(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()
	got := toPublicParticipant(id, nil, false)
	if got.UserID != id.Hex() {
		t.Fatalf("expected user_id %s, got %s", id.Hex(), got.UserID)
	}
	if got.Username != nil || got.DisplayName != nil || got.ProfileImage != nil {
		t.Fatalf("expected nil public fields for missing user, got %+v", got)
	}
	if got.Online || got.LastSeenAt != nil {
		t.Fatalf("expected offline with nil last_seen for missing user, got %+v", got)
	}

	seen := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	user := &authmodel.User{
		ID:           id,
		Username:     "alice",
		DisplayName:  "Alice",
		ProfileImage: "https://cdn.example/a.png",
		PhoneNumber:  "3001234567",
		Email:        "alice@example.com",
		Address:      "secret",
		LastSeenAt:   &seen,
	}
	got = toPublicParticipant(id, user, true)
	if got.Username == nil || *got.Username != "alice" {
		t.Fatalf("unexpected username: %+v", got.Username)
	}
	if got.DisplayName == nil || *got.DisplayName != "Alice" {
		t.Fatalf("unexpected display_name: %+v", got.DisplayName)
	}
	if got.ProfileImage == nil || *got.ProfileImage != "https://cdn.example/a.png" {
		t.Fatalf("unexpected profile_image: %+v", got.ProfileImage)
	}
	if !got.Online || got.LastSeenAt != nil {
		t.Fatalf("online users must hide last_seen, got %+v", got)
	}
	got = toPublicParticipant(id, user, false)
	if got.Online || got.LastSeenAt == nil || !got.LastSeenAt.Equal(seen) {
		t.Fatalf("offline users must expose last_seen, got %+v", got)
	}
}

func TestToLastMessageSummary(t *testing.T) {
	t.Parallel()

	if toLastMessageSummary(nil) != nil {
		t.Fatal("expected nil last_message for empty conversation")
	}

	now := time.Now().UTC()
	replyTo := bson.NewObjectID()
	msg := &model.Message{
		ID:               bson.NewObjectID(),
		SenderID:         bson.NewObjectID(),
		Content:          "hello",
		MessageType:      model.MessageTypeText,
		ReplyToMessageID: &replyTo,
		CreatedAt:        now,
	}
	got := toLastMessageSummary(msg)
	if got == nil || got.MessageID != msg.ID.Hex() || got.Content != "hello" || got.SenderID != msg.SenderID.Hex() {
		t.Fatalf("unexpected summary: %+v", got)
	}
	if got.Sender == nil || got.Sender.UserID != msg.SenderID.Hex() {
		t.Fatalf("expected sender stub, got %+v", got.Sender)
	}
	if got.ReplyToMessageID == nil || *got.ReplyToMessageID != replyTo.Hex() {
		t.Fatalf("expected reply_to_message_id %s, got %+v", replyTo.Hex(), got.ReplyToMessageID)
	}
	if got.Status != model.MessageStatusSent {
		t.Fatalf("expected default status sent, got %q", got.Status)
	}

	named := toLastMessageSummary(msg, map[string]*authmodel.User{
		msg.SenderID.Hex(): {
			ID:          msg.SenderID,
			Username:    "bob",
			DisplayName: "Bob",
		},
	})
	if named.Sender == nil || named.Sender.DisplayName == nil || *named.Sender.DisplayName != "Bob" {
		t.Fatalf("expected sender display_name Bob, got %+v", named.Sender)
	}
}

func TestListMessageHistoryRejectsInvalidConversationID(t *testing.T) {
	t.Parallel()

	svc := &Service{}
	_, err := svc.ListMessageHistory(t.Context(), ListMessageHistoryInput{
		UserID:         bson.NewObjectID(),
		ConversationID: "bad-id",
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestListMessageHistoryRejectsInvalidCursor(t *testing.T) {
	t.Parallel()

	svc := &Service{}
	_, err := svc.ListMessageHistory(t.Context(), ListMessageHistoryInput{
		UserID:         bson.NewObjectID(),
		ConversationID: bson.NewObjectID().Hex(),
		CursorRaw:      "%%%not-base64%%%",
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestListMessageHistoryRejectsInvalidLimit(t *testing.T) {
	t.Parallel()

	svc := &Service{}
	_, err := svc.ListMessageHistory(t.Context(), ListMessageHistoryInput{
		UserID:         bson.NewObjectID(),
		ConversationID: bson.NewObjectID().Hex(),
		LimitRaw:       "0",
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestAuthorizeConversationAccess(t *testing.T) {
	t.Parallel()

	userID := bson.NewObjectID()
	otherID := bson.NewObjectID()

	if err := authorizeConversationAccess(nil, userID); !errors.Is(err, ErrConversationNotFound) {
		t.Fatalf("expected ErrConversationNotFound, got %v", err)
	}

	conv := &model.Conversation{
		Participants: []bson.ObjectID{otherID, bson.NewObjectID()},
	}
	if err := authorizeConversationAccess(conv, userID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}

	conv.Participants = []bson.ObjectID{userID, otherID}
	if err := authorizeConversationAccess(conv, userID); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestMessageCursorRoundTrip(t *testing.T) {
	t.Parallel()

	id := bson.NewObjectID()
	createdAt := time.Date(2026, 11, 26, 10, 0, 0, 123456789, time.UTC)
	encoded := encodeMessageCursor(createdAt, id)

	decoded, err := decodeMessageCursor(encoded)
	if err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if decoded == nil || decoded.ID != id || !decoded.CreatedAt.Equal(createdAt) {
		t.Fatalf("unexpected cursor: %+v", decoded)
	}

	none, err := decodeMessageCursor("")
	if err != nil || none != nil {
		t.Fatalf("expected nil cursor for empty input, got %+v err=%v", none, err)
	}
}

func TestBuildMessageHistoryPageEmpty(t *testing.T) {
	t.Parallel()

	page := buildMessageHistoryPage(nil, 20)
	if page.HasMore || page.NextCursor != nil || len(page.Items) != 0 {
		t.Fatalf("unexpected empty page: %+v", page)
	}
}

func TestBuildMessageHistoryPageOrderingAndCursor(t *testing.T) {
	t.Parallel()

	conversationID := bson.NewObjectID()
	sender := bson.NewObjectID()
	receiver := bson.NewObjectID()
	t1 := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 11, 26, 9, 1, 0, 0, time.UTC)
	t3 := time.Date(2026, 11, 26, 9, 2, 0, 0, time.UTC)

	id1 := bson.NewObjectID()
	id2 := bson.NewObjectID()
	id3 := bson.NewObjectID()
	rows := []model.Message{
		{ID: id1, ConversationID: conversationID, SenderID: sender, ReceiverID: receiver, MessageType: model.MessageTypeText, Content: "one", Status: model.MessageStatusSent, CreatedAt: t1},
		{ID: id2, ConversationID: conversationID, SenderID: receiver, ReceiverID: sender, MessageType: model.MessageTypeText, Content: "two", Status: model.MessageStatusSent, CreatedAt: t2},
		{ID: id3, ConversationID: conversationID, SenderID: sender, ReceiverID: receiver, MessageType: model.MessageTypeText, Content: "three", Status: model.MessageStatusSent, CreatedAt: t3},
	}

	page := buildMessageHistoryPage(rows, 2)
	if !page.HasMore || page.NextCursor == nil {
		t.Fatalf("expected has_more with next_cursor, got %+v", page)
	}
	if len(page.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(page.Items))
	}
	if page.Items[0].Content != "one" || page.Items[1].Content != "two" {
		t.Fatalf("expected chronological order, got %+v", page.Items)
	}
	if page.Items[0].MessageID != id1.Hex() {
		t.Fatalf("expected message_id field, got %s", page.Items[0].MessageID)
	}
	if page.Items[0].Cursor == "" || page.Items[1].Cursor == "" {
		t.Fatal("history items must include resume cursors for offline sync")
	}

	// Offline sync: resume after the last processed item cursor.
	resume, err := decodeMessageCursor(page.Items[1].Cursor)
	if err != nil {
		t.Fatalf("decode item cursor: %v", err)
	}
	if resume.ID != id2 || !resume.CreatedAt.Equal(t2) {
		t.Fatalf("expected resume cursor on second message, got %+v", resume)
	}

	cursor, err := decodeMessageCursor(*page.NextCursor)
	if err != nil {
		t.Fatalf("decode next cursor: %v", err)
	}
	if cursor.ID != id2 || !cursor.CreatedAt.Equal(t2) {
		t.Fatalf("expected cursor on second message, got %+v", cursor)
	}
}

func TestOfflineSyncCursorAdvancesAcrossPages(t *testing.T) {
	t.Parallel()

	conversationID := bson.NewObjectID()
	sender := bson.NewObjectID()
	receiver := bson.NewObjectID()
	t1 := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 11, 26, 9, 1, 0, 0, time.UTC)
	id1 := bson.NewObjectID()
	id2 := bson.NewObjectID()

	page1 := buildMessageHistoryPage([]model.Message{
		{ID: id1, ConversationID: conversationID, SenderID: sender, ReceiverID: receiver, MessageType: model.MessageTypeText, Content: "a", Status: model.MessageStatusSent, CreatedAt: t1},
		{ID: id2, ConversationID: conversationID, SenderID: sender, ReceiverID: receiver, MessageType: model.MessageTypeText, Content: "b", Status: model.MessageStatusSent, CreatedAt: t2},
	}, 1)
	if !page1.HasMore || page1.NextCursor == nil || page1.Items[0].Content != "a" {
		t.Fatalf("unexpected first sync page: %+v", page1)
	}

	after, err := decodeMessageCursor(page1.Items[0].Cursor)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if after.ID != id1 {
		t.Fatalf("sync watermark should be first message, got %s", after.ID.Hex())
	}
}
