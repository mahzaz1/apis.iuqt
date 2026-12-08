package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	authmodel "apis.iuqt/internal/modules/auth/model"
	authrepo "apis.iuqt/internal/modules/auth/repository"
	"apis.iuqt/internal/modules/chat/model"
	chatrepo "apis.iuqt/internal/modules/chat/repository"
	mediamodel "apis.iuqt/internal/modules/media/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

const (
	maxMessageContentLength   = 5000
	defaultConversationsLimit = int64(20)
	maxConversationsLimit     = int64(100)
	defaultMessagesLimit      = int64(20)
	maxMessagesLimit          = int64(100)
	maxReadMessageIDs         = 100
	messageCursorSeparator    = "|"
	// maxAudioDurationSeconds caps optional voice-note duration metadata.
	maxAudioDurationSeconds = 600
)

var (
	// ErrInvalidInput is returned for malformed request fields.
	ErrInvalidInput = errors.New("invalid input")
	// ErrUserNotFound is returned when the receiver does not exist.
	ErrUserNotFound = errors.New("user not found")
	// ErrSelfConversation is returned when a user tries to chat with themselves.
	ErrSelfConversation = errors.New("cannot create a conversation with yourself")
	// ErrNotFriends is returned when the users are not friends.
	ErrNotFriends = errors.New("users are not friends")
	// ErrConversationNotFound is returned when the conversation does not exist.
	ErrConversationNotFound = errors.New("conversation not found")
	// ErrForbidden is returned when the caller cannot access the conversation.
	ErrForbidden = errors.New("forbidden")
	// ErrMessageNotFound is returned when one or more messages cannot be found.
	ErrMessageNotFound = errors.New("message not found")
	// ErrMediaNotFound is returned when referenced upload metadata cannot be found.
	ErrMediaNotFound = errors.New("media not found")
)

// OnlineChecker reports which users currently have an active connection.
type OnlineChecker interface {
	AreOnline(ctx context.Context, userIDs []bson.ObjectID) map[string]bool
}

// MediaLookup loads uploaded media metadata for chat message validation.
type MediaLookup interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*mediamodel.Media, error)
}

// ChatStore is the persistence surface used by the chat service.
// *chatrepo.Repository implements this interface in production.
type ChatStore interface {
	CreatePrivateConversation(ctx context.Context, userA, userB bson.ObjectID) (*model.Conversation, bool, error)
	CreateGroupConversation(ctx context.Context, conv *model.Conversation) (*model.Conversation, error)
	UpdateGroupMeta(ctx context.Context, conversationID bson.ObjectID, name, description *string, imageMediaID *bson.ObjectID, clearImage bool) (*model.Conversation, error)
	ReplaceGroupMembership(ctx context.Context, conversationID bson.ObjectID, participants []bson.ObjectID, members []model.GroupMember, active bool) (*model.Conversation, error)
	FindConversationByID(ctx context.Context, id bson.ObjectID) (*model.Conversation, error)
	AreFriends(ctx context.Context, userA, userB bson.ObjectID) (bool, error)
	SaveMessage(ctx context.Context, msg *model.Message) (*model.Message, error)
	SaveGroupMessage(ctx context.Context, msg *model.Message, recipientIDs []bson.ObjectID) (*model.Message, error)
	UpdateLastMessageAt(ctx context.Context, conversationID bson.ObjectID, at time.Time) error
	MarkMessageDelivered(ctx context.Context, messageID bson.ObjectID, at time.Time) (*model.Message, bool, error)
	MarkGroupReceiptDelivered(ctx context.Context, messageID, userID bson.ObjectID, deliveredAt time.Time) (*model.MessageReceipt, bool, error)
	FindMessagesByIDs(ctx context.Context, ids []bson.ObjectID) ([]model.Message, error)
	FindReceiptsByMessageIDsForUser(ctx context.Context, userID bson.ObjectID, messageIDs []bson.ObjectID) (map[string]model.MessageReceipt, error)
	MarkMessagesRead(ctx context.Context, conversationID, receiverID bson.ObjectID, messageIDs []bson.ObjectID, readAt time.Time) ([]bson.ObjectID, error)
	MarkGroupReceiptsRead(ctx context.Context, conversationID, readerID bson.ObjectID, messageIDs []bson.ObjectID, readAt time.Time) ([]bson.ObjectID, error)
	CountUnreadInConversation(ctx context.Context, receiverID, conversationID bson.ObjectID) (int64, error)
	CountGroupUnreadInConversation(ctx context.Context, userID, conversationID bson.ObjectID) (int64, error)
	CountUnreadTotal(ctx context.Context, receiverID bson.ObjectID) (int64, error)
	CountGroupUnreadTotal(ctx context.Context, userID bson.ObjectID) (int64, error)
	ListConversationsByUser(ctx context.Context, userID bson.ObjectID, limit, offset int64, archivedOnly bool) ([]chatrepo.ListedConversation, int64, error)
	FindLatestMessagesByConversationIDs(ctx context.Context, conversationIDs []bson.ObjectID) (map[string]*model.Message, error)
	CountUnreadByConversations(ctx context.Context, receiverID bson.ObjectID, conversationIDs []bson.ObjectID) (map[string]int64, error)
	CountGroupUnreadByConversations(ctx context.Context, userID bson.ObjectID, conversationIDs []bson.ObjectID) (map[string]int64, error)
	FriendIDsAmong(ctx context.Context, userID bson.ObjectID, otherIDs []bson.ObjectID) (map[string]bool, error)
	ListMessagesByConversationAfter(ctx context.Context, conversationID bson.ObjectID, after *chatrepo.MessageCursor, limit int64) ([]model.Message, error)
	UserTouchedGroup(ctx context.Context, userID, conversationID bson.ObjectID) (bool, error)
	EnsureSoftLeftGroupMember(ctx context.Context, conversationID, userID bson.ObjectID) (*model.Conversation, error)
	SetConversationArchived(ctx context.Context, userID, conversationID bson.ObjectID, archived bool) error
	SetConversationPinned(ctx context.Context, userID, conversationID bson.ObjectID, pinned bool) error
}

// Service holds chat business logic.
type Service struct {
	chat   ChatStore
	users  *authrepo.Repository
	online OnlineChecker
	media  MediaLookup
}

// New creates a chat service. online and media may be nil when unused by the call path.
func New(chat ChatStore, users *authrepo.Repository, online OnlineChecker, media MediaLookup) *Service {
	return &Service{chat: chat, users: users, online: online, media: media}
}

func newServiceWithDeps(chat ChatStore, media MediaLookup) *Service {
	return &Service{chat: chat, media: media}
}

// GetOrCreatePrivateInput is the authenticated create/get private conversation command.
type GetOrCreatePrivateInput struct {
	SenderID   bson.ObjectID
	ReceiverID string
}

// ConversationResponse is the API representation of a private conversation.
type ConversationResponse struct {
	ID            string     `json:"id"`
	Type          string     `json:"type"`
	Participants  []string   `json:"participants"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	LastMessageAt *time.Time `json:"last_message_at,omitempty"`
	Created       bool       `json:"created"`
	// CanMessage is always true here — create/get requires an active friendship.
	CanMessage bool `json:"can_message"`
}

// GetOrCreatePrivateConversation finds or creates a private conversation with a friend.
// SenderID always comes from authentication context; never from the request body.
func (s *Service) GetOrCreatePrivateConversation(ctx context.Context, in GetOrCreatePrivateInput) (*ConversationResponse, error) {
	if in.ReceiverID == "" {
		return nil, fmt.Errorf("%w: receiver_id is required", ErrInvalidInput)
	}

	receiverID, err := bson.ObjectIDFromHex(in.ReceiverID)
	if err != nil {
		return nil, fmt.Errorf("%w: receiver_id must be a valid ObjectID", ErrInvalidInput)
	}

	if receiverID == in.SenderID {
		return nil, ErrSelfConversation
	}

	receiver, err := s.users.FindByID(ctx, receiverID)
	if err != nil {
		return nil, err
	}
	if receiver == nil {
		return nil, ErrUserNotFound
	}

	conv, created, err := s.chat.CreatePrivateConversation(ctx, in.SenderID, receiverID)
	if err != nil {
		if errors.Is(err, chatrepo.ErrNotFriends) {
			return nil, ErrNotFriends
		}
		if errors.Is(err, chatrepo.ErrSameUser) {
			return nil, ErrSelfConversation
		}
		return nil, err
	}

	return toConversationResponse(conv, created), nil
}

// SendTextInput is the authenticated send-text-message command.
type SendTextInput struct {
	SenderID       bson.ObjectID
	ConversationID string
	Content        string
}

// MessageSender is the public profile of a message author (history + live payloads).
type MessageSender struct {
	UserID       string  `json:"user_id"`
	Username     *string `json:"username"`
	DisplayName  *string `json:"display_name"`
	ProfileImage *string `json:"profile_image"`
}

// MessageResponse is the API representation of a chat message.
type MessageResponse struct {
	ID              string         `json:"id"`
	ConversationID  string         `json:"conversation_id"`
	SenderID        string         `json:"sender_id"`
	Sender          *MessageSender `json:"sender,omitempty"`
	ReceiverID      string         `json:"receiver_id,omitempty"`
	MessageType     string         `json:"message_type"`
	Content         string         `json:"content"`
	MediaID         *string        `json:"media_id,omitempty"`
	URL             *string        `json:"url,omitempty"`
	DurationSeconds *int           `json:"duration_seconds,omitempty"`
	Status          string         `json:"status"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
}

// SendTextMessage saves a text message in a private or group conversation.
// SenderID always comes from authentication context; never from the request body.
func (s *Service) SendTextMessage(ctx context.Context, in SendTextInput) (*MessageResponse, error) {
	if in.ConversationID == "" {
		return nil, fmt.Errorf("%w: conversation_id is required", ErrInvalidInput)
	}
	conversationID, err := bson.ObjectIDFromHex(in.ConversationID)
	if err != nil {
		return nil, fmt.Errorf("%w: conversation_id must be a valid ObjectID", ErrInvalidInput)
	}

	content, err := normalizeMessageContent(in.Content)
	if err != nil {
		return nil, err
	}

	conv, err := s.chat.FindConversationByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if err := authorizeSendableConversation(conv, in.SenderID); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	msg := &model.Message{
		ConversationID: conversationID,
		SenderID:       in.SenderID,
		MessageType:    model.MessageTypeText,
		Content:        content,
		Status:         model.MessageStatusSent,
		CreatedAt:      now,
		UpdatedAt:      now,
	}

	saved, err := s.persistMessage(ctx, conv, msg)
	if err != nil {
		return nil, err
	}
	return s.messageResponseWithSender(ctx, saved)
}

// SendMediaInput is the authenticated send-media-message command (image, video, or audio).
type SendMediaInput struct {
	SenderID        bson.ObjectID
	ConversationID  string
	MediaID         string
	Type            string
	DurationSeconds *int
}

// SendImageInput is the authenticated send-image-message command.
type SendImageInput = SendMediaInput

// SendVideoInput is the authenticated send-video-message command.
type SendVideoInput = SendMediaInput

// SendAudioInput is the authenticated send-audio-message command.
type SendAudioInput = SendMediaInput

// SendImageMessage saves an image message that references previously uploaded media.
func (s *Service) SendImageMessage(ctx context.Context, in SendImageInput) (*MessageResponse, error) {
	in.Type = model.MessageTypeImage
	return s.SendMediaMessage(ctx, in)
}

// SendVideoMessage saves a video message that references previously uploaded media.
func (s *Service) SendVideoMessage(ctx context.Context, in SendVideoInput) (*MessageResponse, error) {
	in.Type = model.MessageTypeVideo
	return s.SendMediaMessage(ctx, in)
}

// SendAudioMessage saves an audio/voice-note message that references previously uploaded media.
func (s *Service) SendAudioMessage(ctx context.Context, in SendAudioInput) (*MessageResponse, error) {
	in.Type = model.MessageTypeAudio
	return s.SendMediaMessage(ctx, in)
}

// SendMediaMessage saves an image, video, or audio message that references previously uploaded media.
// SenderID always comes from authentication context; never from the request body.
func (s *Service) SendMediaMessage(ctx context.Context, in SendMediaInput) (*MessageResponse, error) {
	if in.ConversationID == "" {
		return nil, fmt.Errorf("%w: conversation_id is required", ErrInvalidInput)
	}
	conversationID, err := bson.ObjectIDFromHex(in.ConversationID)
	if err != nil {
		return nil, fmt.Errorf("%w: conversation_id must be a valid ObjectID", ErrInvalidInput)
	}

	msgType := strings.TrimSpace(in.Type)
	if msgType == "" {
		return nil, fmt.Errorf("%w: type is required", ErrInvalidInput)
	}
	requiredCategory, err := mediaCategoryForMessageType(msgType)
	if err != nil {
		return nil, err
	}

	duration, err := normalizeDurationSeconds(msgType, in.DurationSeconds)
	if err != nil {
		return nil, err
	}

	mediaID, err := parseObjectID(in.MediaID, "media_id")
	if err != nil {
		return nil, err
	}
	if s.media == nil {
		return nil, fmt.Errorf("media lookup is not configured")
	}

	media, err := s.media.FindByID(ctx, mediaID)
	if err != nil {
		return nil, err
	}
	if media == nil {
		return nil, ErrMediaNotFound
	}
	if media.OwnerID != in.SenderID {
		return nil, ErrForbidden
	}
	if media.Category != requiredCategory {
		return nil, fmt.Errorf("%w: media must be a %s", ErrInvalidInput, requiredCategory)
	}

	conv, err := s.chat.FindConversationByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if err := authorizeSendableConversation(conv, in.SenderID); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	mediaRef := media.ID
	msg := &model.Message{
		ConversationID:  conversationID,
		SenderID:        in.SenderID,
		MessageType:     msgType,
		Content:         "",
		MediaID:         &mediaRef,
		DurationSeconds: duration,
		Status:          model.MessageStatusSent,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	saved, err := s.persistMessage(ctx, conv, msg)
	if err != nil {
		return nil, err
	}
	return s.messageResponseWithSender(ctx, saved)
}

func (s *Service) persistMessage(ctx context.Context, conv *model.Conversation, msg *model.Message) (*model.Message, error) {
	var saved *model.Message
	switch conv.Type {
	case model.ConversationTypePrivate:
		receiverID, ok := otherParticipant(conv.Participants, msg.SenderID)
		if !ok {
			return nil, ErrForbidden
		}
		friends, err := s.chat.AreFriends(ctx, msg.SenderID, receiverID)
		if err != nil {
			return nil, err
		}
		if !friends {
			return nil, ErrNotFriends
		}
		msg.ReceiverID = receiverID
		var errSave error
		saved, errSave = s.chat.SaveMessage(ctx, msg)
		if errSave != nil {
			return nil, errSave
		}
	case model.ConversationTypeGroup:
		recipients := make([]bson.ObjectID, 0, len(conv.Members))
		for _, id := range conv.ActiveMemberIDs() {
			if id != msg.SenderID {
				recipients = append(recipients, id)
			}
		}
		var errSave error
		saved, errSave = s.chat.SaveGroupMessage(ctx, msg, recipients)
		if errSave != nil {
			return nil, errSave
		}
	default:
		return nil, fmt.Errorf("%w: unsupported conversation type", ErrInvalidInput)
	}
	if err := s.chat.UpdateLastMessageAt(ctx, conv.ID, saved.CreatedAt); err != nil {
		if errors.Is(err, chatrepo.ErrConversationNotFound) {
			return nil, ErrConversationNotFound
		}
		return nil, err
	}
	return saved, nil
}

func authorizeSendableConversation(conv *model.Conversation, senderID bson.ObjectID) error {
	if conv == nil {
		return ErrConversationNotFound
	}
	switch conv.Type {
	case model.ConversationTypePrivate:
		if !conv.IsActive() {
			return ErrConversationNotFound
		}
		if !isParticipant(conv.Participants, senderID) {
			return ErrForbidden
		}
		if len(conv.Participants) != 2 {
			return fmt.Errorf("%w: private conversation must have exactly two participants", ErrInvalidInput)
		}
	case model.ConversationTypeGroup:
		// Former members / inactive groups stay readable but cannot send → 403 (not 404).
		if !isParticipant(conv.Participants, senderID) {
			if _, ok := conv.FindMember(senderID); !ok {
				return ErrForbidden
			}
		}
		if !conv.IsActive() || !conv.IsActiveMember(senderID) {
			return ErrForbidden
		}
	default:
		return fmt.Errorf("%w: unsupported conversation type", ErrInvalidInput)
	}
	return nil
}

func mediaCategoryForMessageType(msgType string) (string, error) {
	switch msgType {
	case model.MessageTypeImage:
		return mediamodel.CategoryImage, nil
	case model.MessageTypeVideo:
		return mediamodel.CategoryVideo, nil
	case model.MessageTypeAudio:
		return mediamodel.CategoryAudio, nil
	default:
		return "", fmt.Errorf("%w: type must be %q, %q, or %q", ErrInvalidInput, model.MessageTypeImage, model.MessageTypeVideo, model.MessageTypeAudio)
	}
}

func normalizeDurationSeconds(msgType string, raw *int) (*int, error) {
	if raw == nil {
		return nil, nil
	}
	if msgType != model.MessageTypeAudio {
		return nil, fmt.Errorf("%w: duration_seconds is only supported for audio messages", ErrInvalidInput)
	}
	if *raw < 1 || *raw > maxAudioDurationSeconds {
		return nil, fmt.Errorf("%w: duration_seconds must be between 1 and %d", ErrInvalidInput, maxAudioDurationSeconds)
	}
	v := *raw
	return &v, nil
}

// DeliveredReceipt is the payload for message.delivered notifications.
type DeliveredReceipt struct {
	ConversationID string    `json:"conversation_id"`
	MessageID      string    `json:"message_id"`
	DeliveredAt    time.Time `json:"delivered_at"`
	UserID         string    `json:"user_id,omitempty"`
	SenderID       string    `json:"-"`
	Changed        bool      `json:"-"`
}

// ReadReceipt is the payload for message.read notifications and HTTP responses.
type ReadReceipt struct {
	ConversationID string    `json:"conversation_id"`
	MessageIDs     []string  `json:"message_ids"`
	ReadAt         time.Time `json:"read_at"`
	UnreadCount    int64     `json:"unread_count"`
	UserID         string    `json:"user_id,omitempty"`
	SenderID       string    `json:"-"`
	SenderIDs      []string  `json:"-"`
	ReaderID       string    `json:"-"`
}

// TotalUnreadResponse is the total unread badge payload.
type TotalUnreadResponse struct {
	TotalUnread int64 `json:"total_unread"`
}

// MessageNewPayload is message.new WebSocket data with conversation unread count.
// Cursor lets reconnecting clients advance their per-conversation sync watermark.
type MessageNewPayload struct {
	ID              string         `json:"id"`
	ConversationID  string         `json:"conversation_id"`
	SenderID        string         `json:"sender_id"`
	Sender          *MessageSender `json:"sender,omitempty"`
	ReceiverID      string         `json:"receiver_id,omitempty"`
	MessageType     string         `json:"message_type"`
	Content         string         `json:"content"`
	MediaID         *string        `json:"media_id,omitempty"`
	URL             *string        `json:"url,omitempty"`
	DurationSeconds *int           `json:"duration_seconds,omitempty"`
	Status          string         `json:"status"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	UnreadCount     int64          `json:"unread_count"`
	Cursor          string         `json:"cursor"`
}

// MarkReadInput is the authenticated mark-messages-read command.
type MarkReadInput struct {
	ReaderID       bson.ObjectID
	ConversationID string
	MessageIDs     []string
}

// MarkMessageDelivered upgrades a private message from sent to delivered when WS delivery succeeds.
// Duplicate calls and already-read messages are no-ops (Changed=false).
func (s *Service) MarkMessageDelivered(ctx context.Context, messageID string) (*DeliveredReceipt, error) {
	oid, err := parseObjectID(messageID, "message_id")
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	updated, changed, err := s.chat.MarkMessageDelivered(ctx, oid, now)
	if err != nil {
		return nil, err
	}
	if !changed || updated == nil {
		return &DeliveredReceipt{Changed: false}, nil
	}

	return &DeliveredReceipt{
		ConversationID: updated.ConversationID.Hex(),
		MessageID:      updated.ID.Hex(),
		DeliveredAt:    now,
		UserID:         updated.ReceiverID.Hex(),
		SenderID:       updated.SenderID.Hex(),
		Changed:        true,
	}, nil
}

// MarkGroupMessageDelivered upgrades one member's group receipt to delivered.
func (s *Service) MarkGroupMessageDelivered(ctx context.Context, messageID string, userID bson.ObjectID) (*DeliveredReceipt, error) {
	oid, err := parseObjectID(messageID, "message_id")
	if err != nil {
		return nil, err
	}
	messages, err := s.chat.FindMessagesByIDs(ctx, []bson.ObjectID{oid})
	if err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, ErrMessageNotFound
	}
	msg := messages[0]
	if !msg.ReceiverID.IsZero() {
		return nil, fmt.Errorf("%w: not a group message", ErrInvalidInput)
	}

	now := time.Now().UTC()
	updated, changed, err := s.chat.MarkGroupReceiptDelivered(ctx, oid, userID, now)
	if err != nil {
		return nil, err
	}
	if !changed || updated == nil {
		return &DeliveredReceipt{Changed: false}, nil
	}
	return &DeliveredReceipt{
		ConversationID: updated.ConversationID.Hex(),
		MessageID:      updated.MessageID.Hex(),
		DeliveredAt:    now,
		UserID:         userID.Hex(),
		SenderID:       msg.SenderID.Hex(),
		Changed:        true,
	}, nil
}

// MarkMessagesRead marks received messages as read for the authenticated reader.
func (s *Service) MarkMessagesRead(ctx context.Context, in MarkReadInput) (*ReadReceipt, error) {
	conversationID, err := parseObjectID(in.ConversationID, "conversation_id")
	if err != nil {
		return nil, err
	}
	if len(in.MessageIDs) == 0 {
		return nil, fmt.Errorf("%w: message_ids is required", ErrInvalidInput)
	}
	if len(in.MessageIDs) > maxReadMessageIDs {
		return nil, fmt.Errorf("%w: message_ids must contain at most %d items", ErrInvalidInput, maxReadMessageIDs)
	}

	messageIDs, err := parseUniqueObjectIDs(in.MessageIDs, "message_ids")
	if err != nil {
		return nil, err
	}

	conv, err := s.chat.FindConversationByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if conv, err = s.authorizeConversationAccess(ctx, conv, in.ReaderID); err != nil {
		return nil, err
	}

	messages, err := s.chat.FindMessagesByIDs(ctx, messageIDs)
	if err != nil {
		return nil, err
	}
	if len(messages) != len(messageIDs) {
		return nil, ErrMessageNotFound
	}

	readAt := time.Now().UTC()
	var (
		updatedIDs []bson.ObjectID
		senderID   bson.ObjectID
		senderIDs  []string
		unreadCount int64
	)

	if conv.Type == model.ConversationTypeGroup {
		senderIDs, err = validateGroupMessagesForRead(in.ReaderID, conversationID, messages)
		if err != nil {
			return nil, err
		}
		updatedIDs, err = s.chat.MarkGroupReceiptsRead(ctx, conversationID, in.ReaderID, messageIDs, readAt)
		if err != nil {
			return nil, err
		}
		unreadCount, err = s.chat.CountGroupUnreadInConversation(ctx, in.ReaderID, conversationID)
		if err != nil {
			return nil, err
		}
	} else {
		senderID, err = validateMessagesForRead(in.ReaderID, conversationID, messages)
		if err != nil {
			return nil, err
		}
		updatedIDs, err = s.chat.MarkMessagesRead(ctx, conversationID, in.ReaderID, messageIDs, readAt)
		if err != nil {
			return nil, err
		}
		unreadCount, err = s.chat.CountUnreadInConversation(ctx, in.ReaderID, conversationID)
		if err != nil {
			return nil, err
		}
	}

	ids := make([]string, 0, len(updatedIDs))
	for _, id := range updatedIDs {
		ids = append(ids, id.Hex())
	}

	receipt := &ReadReceipt{
		ConversationID: conversationID.Hex(),
		MessageIDs:     ids,
		ReadAt:         readAt,
		UnreadCount:    unreadCount,
		UserID:         in.ReaderID.Hex(),
		ReaderID:       in.ReaderID.Hex(),
		SenderIDs:      senderIDs,
	}
	if !senderID.IsZero() {
		receipt.SenderID = senderID.Hex()
	} else if len(senderIDs) == 1 {
		receipt.SenderID = senderIDs[0]
	}
	return receipt, nil
}

// GetTotalUnreadCount returns unread private + group messages for the authenticated user.
func (s *Service) GetTotalUnreadCount(ctx context.Context, userID bson.ObjectID) (*TotalUnreadResponse, error) {
	privateTotal, err := s.chat.CountUnreadTotal(ctx, userID)
	if err != nil {
		return nil, err
	}
	groupTotal, err := s.chat.CountGroupUnreadTotal(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &TotalUnreadResponse{TotalUnread: privateTotal + groupTotal}, nil
}

// CountUnreadInConversation returns unread messages for one conversation and receiver.
func (s *Service) CountUnreadInConversation(ctx context.Context, userID bson.ObjectID, conversationID string) (int64, error) {
	oid, err := parseObjectID(conversationID, "conversation_id")
	if err != nil {
		return 0, err
	}
	conv, err := s.chat.FindConversationByID(ctx, oid)
	if err != nil {
		return 0, err
	}
	if conv != nil && conv.Type == model.ConversationTypeGroup {
		return s.chat.CountGroupUnreadInConversation(ctx, userID, oid)
	}
	return s.chat.CountUnreadInConversation(ctx, userID, oid)
}

// BuildMessageNewPayload attaches a recipient's conversation unread count to a saved message.
// For group messages, recipientID must be provided (the user receiving message.new).
func (s *Service) BuildMessageNewPayload(ctx context.Context, msg *MessageResponse, recipientID ...bson.ObjectID) (*MessageNewPayload, error) {
	if msg == nil {
		return nil, fmt.Errorf("%w: message is required", ErrInvalidInput)
	}
	conversationID, err := bson.ObjectIDFromHex(msg.ConversationID)
	if err != nil {
		return nil, fmt.Errorf("%w: conversation_id is invalid", ErrInvalidInput)
	}

	var unreadUser bson.ObjectID
	if len(recipientID) > 0 && !recipientID[0].IsZero() {
		unreadUser = recipientID[0]
	} else if msg.ReceiverID != "" {
		unreadUser, err = bson.ObjectIDFromHex(msg.ReceiverID)
		if err != nil {
			return nil, fmt.Errorf("%w: receiver_id is invalid", ErrInvalidInput)
		}
	} else {
		return nil, fmt.Errorf("%w: recipient is required for group message.new", ErrInvalidInput)
	}

	unreadCount, err := s.CountUnreadInConversation(ctx, unreadUser, conversationID.Hex())
	if err != nil {
		return nil, err
	}
	messageOID, err := bson.ObjectIDFromHex(msg.ID)
	if err != nil {
		return nil, fmt.Errorf("%w: message id is invalid", ErrInvalidInput)
	}
	return &MessageNewPayload{
		ID:              msg.ID,
		ConversationID:  msg.ConversationID,
		SenderID:        msg.SenderID,
		Sender:          msg.Sender,
		ReceiverID:      msg.ReceiverID,
		MessageType:     msg.MessageType,
		Content:         msg.Content,
		MediaID:         msg.MediaID,
		URL:             msg.URL,
		DurationSeconds: msg.DurationSeconds,
		Status:          msg.Status,
		CreatedAt:       msg.CreatedAt,
		UpdatedAt:       msg.UpdatedAt,
		UnreadCount:     unreadCount,
		Cursor:          encodeMessageCursor(msg.CreatedAt, messageOID),
	}, nil
}

func validateMessagesForRead(readerID, conversationID bson.ObjectID, messages []model.Message) (bson.ObjectID, error) {
	var senderID bson.ObjectID
	for _, msg := range messages {
		if msg.ConversationID != conversationID {
			return bson.ObjectID{}, fmt.Errorf("%w: message does not belong to conversation", ErrInvalidInput)
		}
		if msg.ReceiverID != readerID {
			// Includes attempts to mark your own sent messages as read.
			return bson.ObjectID{}, ErrForbidden
		}
		if senderID.IsZero() {
			senderID = msg.SenderID
			continue
		}
		if msg.SenderID != senderID {
			return bson.ObjectID{}, fmt.Errorf("%w: message_ids must share the same sender", ErrInvalidInput)
		}
	}
	return senderID, nil
}

func validateGroupMessagesForRead(readerID, conversationID bson.ObjectID, messages []model.Message) ([]string, error) {
	senderSet := make(map[string]struct{}, len(messages))
	for _, msg := range messages {
		if msg.ConversationID != conversationID {
			return nil, fmt.Errorf("%w: message does not belong to conversation", ErrInvalidInput)
		}
		if !msg.ReceiverID.IsZero() {
			return nil, fmt.Errorf("%w: message is not a group message", ErrInvalidInput)
		}
		if msg.SenderID == readerID {
			return nil, ErrForbidden
		}
		senderSet[msg.SenderID.Hex()] = struct{}{}
	}
	out := make([]string, 0, len(senderSet))
	for id := range senderSet {
		out = append(out, id)
	}
	return out, nil
}

func parseUniqueObjectIDs(rawIDs []string, field string) ([]bson.ObjectID, error) {
	out := make([]bson.ObjectID, 0, len(rawIDs))
	seen := make(map[string]struct{}, len(rawIDs))
	for _, raw := range rawIDs {
		if raw == "" {
			return nil, fmt.Errorf("%w: %s contains an empty id", ErrInvalidInput, field)
		}
		oid, err := bson.ObjectIDFromHex(raw)
		if err != nil {
			return nil, fmt.Errorf("%w: %s must contain valid ObjectIDs", ErrInvalidInput, field)
		}
		key := oid.Hex()
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, oid)
	}
	return out, nil
}

// PublicParticipant is the other user's public profile fields for a conversation list item.
type PublicParticipant struct {
	UserID       string     `json:"user_id"`
	Username     *string    `json:"username"`
	DisplayName  *string    `json:"display_name"`
	ProfileImage *string    `json:"profile_image"`
	Online       bool       `json:"online"`
	LastSeenAt   *time.Time `json:"last_seen_at"` // null while online or never seen
}

// LastMessageSummary is the latest message preview for a conversation list item.
type LastMessageSummary struct {
	MessageID       string         `json:"message_id"`
	Content         string         `json:"content"`
	MessageType     string         `json:"message_type"`
	MediaID         *string        `json:"media_id,omitempty"`
	DurationSeconds *int           `json:"duration_seconds,omitempty"`
	SenderID        string         `json:"sender_id"`
	Sender          *MessageSender `json:"sender,omitempty"`
	CreatedAt       time.Time      `json:"created_at"`
}

// ConversationListItem is one conversation in the authenticated user's inbox list.
type ConversationListItem struct {
	ConversationID string              `json:"conversation_id"`
	Type           string              `json:"type"`
	Participant    *PublicParticipant  `json:"participant,omitempty"`
	Name           string              `json:"name,omitempty"`
	Description    string              `json:"description,omitempty"`
	ImageMediaID   *string             `json:"image_media_id,omitempty"`
	ImageURL       *string             `json:"image_url,omitempty"`
	MembersCount   int                 `json:"members_count,omitempty"`
	MyRole         string              `json:"my_role,omitempty"`
	LastMessage    *LastMessageSummary `json:"last_message"`
	UnreadCount    int64               `json:"unread_count"`
	// CanMessage is true when the viewer may send messages.
	CanMessage bool `json:"can_message"`
	// Archived is true when this viewer has archived the conversation.
	Archived bool `json:"archived"`
	// Pinned is true when this viewer pinned the conversation (main inbox sorts these first).
	Pinned bool `json:"pinned"`
}

// ArchiveConversationResponse is returned after archive / unarchive.
type ArchiveConversationResponse struct {
	ConversationID string `json:"conversation_id"`
	Archived       bool   `json:"archived"`
}

// PinConversationResponse is returned after pin / unpin.
type PinConversationResponse struct {
	ConversationID string `json:"conversation_id"`
	Pinned         bool   `json:"pinned"`
}

// ConversationListResponse is a paginated conversation list.
type ConversationListResponse struct {
	Items  []ConversationListItem `json:"items"`
	Limit  int64                  `json:"limit"`
	Offset int64                  `json:"offset"`
	Total  int64                  `json:"total"`
}

// ListConversations returns the authenticated user's inbox (excludes archived).
func (s *Service) ListConversations(ctx context.Context, userID bson.ObjectID, limitRaw, offsetRaw string) (*ConversationListResponse, error) {
	return s.listConversationsFiltered(ctx, userID, limitRaw, offsetRaw, false)
}

// ListArchivedConversations returns conversations this user archived.
func (s *Service) ListArchivedConversations(ctx context.Context, userID bson.ObjectID, limitRaw, offsetRaw string) (*ConversationListResponse, error) {
	return s.listConversationsFiltered(ctx, userID, limitRaw, offsetRaw, true)
}

// ArchiveConversation marks a conversation archived for this user only.
func (s *Service) ArchiveConversation(ctx context.Context, userID bson.ObjectID, conversationID string) (*ArchiveConversationResponse, error) {
	return s.setConversationArchived(ctx, userID, conversationID, true)
}

// UnarchiveConversation restores a conversation to this user's main inbox.
func (s *Service) UnarchiveConversation(ctx context.Context, userID bson.ObjectID, conversationID string) (*ArchiveConversationResponse, error) {
	return s.setConversationArchived(ctx, userID, conversationID, false)
}

func (s *Service) setConversationArchived(ctx context.Context, userID bson.ObjectID, conversationID string, archived bool) (*ArchiveConversationResponse, error) {
	oid, err := parseObjectID(conversationID, "conversation_id")
	if err != nil {
		return nil, err
	}
	conv, err := s.chat.FindConversationByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	if _, err := s.authorizeConversationAccess(ctx, conv, userID); err != nil {
		return nil, err
	}
	if err := s.chat.SetConversationArchived(ctx, userID, oid, archived); err != nil {
		return nil, err
	}
	return &ArchiveConversationResponse{
		ConversationID: oid.Hex(),
		Archived:       archived,
	}, nil
}

// PinConversation pins a conversation for this user (shows at top of inbox).
func (s *Service) PinConversation(ctx context.Context, userID bson.ObjectID, conversationID string) (*PinConversationResponse, error) {
	return s.setConversationPinned(ctx, userID, conversationID, true)
}

// UnpinConversation removes the pin; chat returns to last-activity ordering.
func (s *Service) UnpinConversation(ctx context.Context, userID bson.ObjectID, conversationID string) (*PinConversationResponse, error) {
	return s.setConversationPinned(ctx, userID, conversationID, false)
}

func (s *Service) setConversationPinned(ctx context.Context, userID bson.ObjectID, conversationID string, pinned bool) (*PinConversationResponse, error) {
	oid, err := parseObjectID(conversationID, "conversation_id")
	if err != nil {
		return nil, err
	}
	conv, err := s.chat.FindConversationByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	if _, err := s.authorizeConversationAccess(ctx, conv, userID); err != nil {
		return nil, err
	}
	if err := s.chat.SetConversationPinned(ctx, userID, oid, pinned); err != nil {
		return nil, err
	}
	return &PinConversationResponse{
		ConversationID: oid.Hex(),
		Pinned:         pinned,
	}, nil
}

// listConversationsFiltered returns private and group conversations with
// latest message preview and unread counts. archivedOnly selects archive inbox.
func (s *Service) listConversationsFiltered(ctx context.Context, userID bson.ObjectID, limitRaw, offsetRaw string, archivedOnly bool) (*ConversationListResponse, error) {
	limit, offset, err := parsePagination(limitRaw, offsetRaw)
	if err != nil {
		return nil, err
	}

	listed, total, err := s.chat.ListConversationsByUser(ctx, userID, limit, offset, archivedOnly)
	if err != nil {
		return nil, err
	}

	// Self-heal hard-removed former members so later leave/list stays consistent.
	for i := range listed {
		conv := &listed[i].Conversation
		if conv.Type != model.ConversationTypeGroup {
			continue
		}
		if conv.IsActiveMember(userID) || isParticipant(conv.Participants, userID) {
			continue
		}
		if _, ok := conv.FindMember(userID); ok {
			continue
		}
		healed, healErr := s.chat.EnsureSoftLeftGroupMember(ctx, conv.ID, userID)
		if healErr == nil && healed != nil {
			listed[i].Conversation = *healed
		}
	}

	conversationIDs := make([]bson.ObjectID, 0, len(listed))
	privateIDs := make([]bson.ObjectID, 0, len(listed))
	groupIDs := make([]bson.ObjectID, 0, len(listed))
	participantIDs := make([]bson.ObjectID, 0, len(listed))
	for _, row := range listed {
		conv := row.Conversation
		conversationIDs = append(conversationIDs, conv.ID)
		switch conv.Type {
		case model.ConversationTypePrivate:
			privateIDs = append(privateIDs, conv.ID)
			if other, ok := otherParticipant(conv.Participants, userID); ok {
				participantIDs = append(participantIDs, other)
			}
		case model.ConversationTypeGroup:
			groupIDs = append(groupIDs, conv.ID)
		}
	}

	latestByConversation, err := s.chat.FindLatestMessagesByConversationIDs(ctx, conversationIDs)
	if err != nil {
		return nil, err
	}

	// Batch-load private peer profiles + last-message authors (needed for group inbox preview).
	profileIDs := append([]bson.ObjectID{}, participantIDs...)
	seenProfile := make(map[string]struct{}, len(participantIDs)+len(latestByConversation))
	for _, id := range participantIDs {
		seenProfile[id.Hex()] = struct{}{}
	}
	for _, msg := range latestByConversation {
		if msg == nil || msg.SenderID.IsZero() {
			continue
		}
		key := msg.SenderID.Hex()
		if _, ok := seenProfile[key]; ok {
			continue
		}
		seenProfile[key] = struct{}{}
		profileIDs = append(profileIDs, msg.SenderID)
	}

	usersByID, err := s.usersByID(ctx, profileIDs)
	if err != nil {
		return nil, err
	}
	privateUnread, err := s.chat.CountUnreadByConversations(ctx, userID, privateIDs)
	if err != nil {
		return nil, err
	}
	groupUnread, err := s.chat.CountGroupUnreadByConversations(ctx, userID, groupIDs)
	if err != nil {
		return nil, err
	}
	canMessageByUser, err := s.chat.FriendIDsAmong(ctx, userID, participantIDs)
	if err != nil {
		return nil, err
	}
	onlineByUser := s.onlineByIDs(ctx, participantIDs)

	items := make([]ConversationListItem, 0, len(listed))
	for _, row := range listed {
		conv := row.Conversation
		item := ConversationListItem{
			ConversationID: conv.ID.Hex(),
			Type:           conv.Type,
			LastMessage:    toLastMessageSummary(latestByConversation[conv.ID.Hex()], usersByID),
			Archived:       archivedOnly,
			Pinned:         row.Pinned,
		}
		switch conv.Type {
		case model.ConversationTypePrivate:
			otherID, ok := otherParticipant(conv.Participants, userID)
			if !ok {
				continue
			}
			participant := toPublicParticipant(otherID, usersByID[otherID.Hex()], onlineByUser[otherID.Hex()])
			item.Participant = &participant
			item.UnreadCount = privateUnread[conv.ID.Hex()]
			item.CanMessage = canMessageByUser[otherID.Hex()]
		case model.ConversationTypeGroup:
			item.Name = conv.Name
			item.Description = conv.Description
			item.ImageMediaID = mediaIDString(conv.ImageMediaID)
			if item.ImageMediaID != nil {
				item.ImageURL = mediaURLString(*item.ImageMediaID)
			}
			item.MembersCount = conv.ActiveMemberCount()
			item.MyRole = conv.MemberRole(userID)
			item.UnreadCount = groupUnread[conv.ID.Hex()]
			// Same pattern as unfriend: thread stays listed, messaging blocked after leave/remove.
			item.CanMessage = conv.IsActive() && conv.IsActiveMember(userID)
		default:
			continue
		}
		items = append(items, item)
	}

	return &ConversationListResponse{
		Items:  items,
		Limit:  limit,
		Offset: offset,
		Total:  total,
	}, nil
}

func (s *Service) usersByID(ctx context.Context, ids []bson.ObjectID) (map[string]*authmodel.User, error) {
	users, err := s.users.FindByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*authmodel.User, len(users))
	for _, user := range users {
		out[user.ID.Hex()] = user
	}
	return out, nil
}

func (s *Service) onlineByIDs(ctx context.Context, ids []bson.ObjectID) map[string]bool {
	if s == nil || s.online == nil || len(ids) == 0 {
		return map[string]bool{}
	}
	return s.online.AreOnline(ctx, ids)
}

func toPublicParticipant(userID bson.ObjectID, user *authmodel.User, online bool) PublicParticipant {
	participant := PublicParticipant{
		UserID: userID.Hex(),
		Online: online,
	}
	if user == nil {
		return participant
	}
	participant.Username = optionalString(user.Username)
	participant.DisplayName = optionalString(user.DisplayName)
	participant.ProfileImage = optionalString(user.ProfileImage)
	if !online {
		participant.LastSeenAt = user.LastSeenAt
	}
	return participant
}

func toLastMessageSummary(msg *model.Message, usersByID ...map[string]*authmodel.User) *LastMessageSummary {
	if msg == nil {
		return nil
	}
	summary := &LastMessageSummary{
		MessageID:       msg.ID.Hex(),
		Content:         msg.Content,
		MessageType:     msg.MessageType,
		MediaID:         mediaIDString(msg.MediaID),
		DurationSeconds: cloneIntPtr(msg.DurationSeconds),
		SenderID:        msg.SenderID.Hex(),
		CreatedAt:       msg.CreatedAt,
	}
	var user *authmodel.User
	if len(usersByID) > 0 && usersByID[0] != nil {
		user = usersByID[0][msg.SenderID.Hex()]
	}
	summary.Sender = toMessageSender(msg.SenderID, user)
	return summary
}

// HistoryMessageItem is one message in a conversation history page.
// Cursor is an opaque resume token for this message: pass it as ?cursor= to
// fetch messages strictly after it (offline sync / reconnection catch-up).
type HistoryMessageItem struct {
	MessageID       string         `json:"message_id"`
	ConversationID  string         `json:"conversation_id"`
	SenderID        string         `json:"sender_id"`
	Sender          *MessageSender `json:"sender,omitempty"`
	ReceiverID      string         `json:"receiver_id,omitempty"`
	MessageType     string         `json:"message_type"`
	Content         string         `json:"content"`
	MediaID         *string        `json:"media_id,omitempty"`
	URL             *string        `json:"url,omitempty"`
	DurationSeconds *int           `json:"duration_seconds,omitempty"`
	Status          string         `json:"status"`
	CreatedAt       time.Time      `json:"created_at"`
	Cursor          string         `json:"cursor"`
}

// MessageHistoryResponse is a cursor-paginated message history page.
type MessageHistoryResponse struct {
	Items      []HistoryMessageItem `json:"items"`
	Limit      int64                `json:"limit"`
	NextCursor *string              `json:"next_cursor"`
	HasMore    bool                 `json:"has_more"`
	// CanMessage is true when the viewer may send messages in this conversation.
	CanMessage bool `json:"can_message"`
	// Online / LastSeenAt describe the other participant (WhatsApp-style).
	Online     bool       `json:"online"`
	LastSeenAt *time.Time `json:"last_seen_at"`
}

// ListMessageHistoryInput is the authenticated message-history query.
type ListMessageHistoryInput struct {
	UserID         bson.ObjectID
	ConversationID string
	LimitRaw       string
	CursorRaw      string
}

// ListMessageHistory returns chronological messages for a conversation the user belongs to.
func (s *Service) ListMessageHistory(ctx context.Context, in ListMessageHistoryInput) (*MessageHistoryResponse, error) {
	conversationID, err := parseObjectID(in.ConversationID, "conversation_id")
	if err != nil {
		return nil, err
	}

	limit, err := parseLimit(in.LimitRaw, defaultMessagesLimit, maxMessagesLimit)
	if err != nil {
		return nil, err
	}

	after, err := decodeMessageCursor(in.CursorRaw)
	if err != nil {
		return nil, err
	}

	conv, err := s.chat.FindConversationByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if conv, err = s.authorizeConversationAccess(ctx, conv, in.UserID); err != nil {
		return nil, err
	}

	canMessage := false
	online := false
	var lastSeenAt *time.Time
	switch conv.Type {
	case model.ConversationTypePrivate:
		if otherID, ok := otherParticipant(conv.Participants, in.UserID); ok {
			friends, err := s.chat.AreFriends(ctx, in.UserID, otherID)
			if err != nil {
				return nil, err
			}
			canMessage = friends
			online = s.onlineByIDs(ctx, []bson.ObjectID{otherID})[otherID.Hex()]
			if !online {
				if other, err := s.users.FindByID(ctx, otherID); err != nil {
					return nil, err
				} else if other != nil {
					lastSeenAt = other.LastSeenAt
				}
			}
		}
	case model.ConversationTypeGroup:
		canMessage = conv.IsActive() && conv.IsActiveMember(in.UserID)
	}

	rows, err := s.chat.ListMessagesByConversationAfter(ctx, conversationID, after, limit+1)
	if err != nil {
		return nil, err
	}

	page := buildMessageHistoryPage(rows, limit)
	if conv.Type == model.ConversationTypeGroup {
		messageIDs := make([]bson.ObjectID, 0, len(page.Items))
		for _, item := range page.Items {
			if oid, err := bson.ObjectIDFromHex(item.MessageID); err == nil {
				messageIDs = append(messageIDs, oid)
			}
		}
		receipts, err := s.chat.FindReceiptsByMessageIDsForUser(ctx, in.UserID, messageIDs)
		if err != nil {
			return nil, err
		}
		for i := range page.Items {
			if page.Items[i].SenderID == in.UserID.Hex() {
				page.Items[i].Status = model.MessageStatusSent
				continue
			}
			if receipt, ok := receipts[page.Items[i].MessageID]; ok {
				page.Items[i].Status = receipt.Status
			}
		}
	}
	if err := s.attachHistorySenders(ctx, page.Items); err != nil {
		return nil, err
	}
	page.CanMessage = canMessage
	page.Online = online
	page.LastSeenAt = lastSeenAt
	return page, nil
}

// attachHistorySenders fills sender username / display_name / profile_image on history items.
func (s *Service) attachHistorySenders(ctx context.Context, items []HistoryMessageItem) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]bson.ObjectID, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		if item.SenderID == "" {
			continue
		}
		if _, ok := seen[item.SenderID]; ok {
			continue
		}
		oid, err := bson.ObjectIDFromHex(item.SenderID)
		if err != nil {
			continue
		}
		seen[item.SenderID] = struct{}{}
		ids = append(ids, oid)
	}
	var users map[string]*authmodel.User
	if s != nil && s.users != nil {
		var err error
		users, err = s.usersByID(ctx, ids)
		if err != nil {
			return err
		}
	}
	for i := range items {
		oid, err := bson.ObjectIDFromHex(items[i].SenderID)
		if err != nil {
			continue
		}
		var user *authmodel.User
		if users != nil {
			user = users[items[i].SenderID]
		}
		items[i].Sender = toMessageSender(oid, user)
	}
	return nil
}

func (s *Service) messageResponseWithSender(ctx context.Context, msg *model.Message) (*MessageResponse, error) {
	resp := toMessageResponse(msg)
	if msg == nil {
		return resp, nil
	}
	if s == nil || s.users == nil {
		resp.Sender = toMessageSender(msg.SenderID, nil)
		return resp, nil
	}
	user, err := s.users.FindByID(ctx, msg.SenderID)
	if err != nil {
		return nil, err
	}
	resp.Sender = toMessageSender(msg.SenderID, user)
	return resp, nil
}

func toMessageSender(userID bson.ObjectID, user *authmodel.User) *MessageSender {
	sender := &MessageSender{UserID: userID.Hex()}
	if user == nil {
		return sender
	}
	sender.Username = optionalString(user.Username)
	sender.DisplayName = optionalString(user.DisplayName)
	sender.ProfileImage = optionalString(user.ProfileImage)
	return sender
}

// authorizeConversationAccess allows current participants and former group members
// (including hard-removed users recovered via message/receipt history).
func (s *Service) authorizeConversationAccess(ctx context.Context, conv *model.Conversation, userID bson.ObjectID) (*model.Conversation, error) {
	if conv == nil {
		return nil, ErrConversationNotFound
	}
	if isParticipant(conv.Participants, userID) {
		return conv, nil
	}
	if conv.Type != model.ConversationTypeGroup {
		return nil, ErrForbidden
	}
	if _, ok := conv.FindMember(userID); ok {
		healed, err := s.chat.EnsureSoftLeftGroupMember(ctx, conv.ID, userID)
		if err == nil && healed != nil {
			return healed, nil
		}
		return conv, nil
	}
	touched, err := s.chat.UserTouchedGroup(ctx, userID, conv.ID)
	if err != nil {
		return nil, err
	}
	if !touched {
		return nil, ErrForbidden
	}
	healed, err := s.chat.EnsureSoftLeftGroupMember(ctx, conv.ID, userID)
	if err == nil && healed != nil {
		return healed, nil
	}
	return conv, nil
}

// authorizeConversationAccess keeps a package-level helper for simple unit tests.
func authorizeConversationAccess(conv *model.Conversation, userID bson.ObjectID) error {
	if conv == nil {
		return ErrConversationNotFound
	}
	if isParticipant(conv.Participants, userID) {
		return nil
	}
	if conv.Type == model.ConversationTypeGroup {
		if _, ok := conv.FindMember(userID); ok {
			return nil
		}
	}
	return ErrForbidden
}

func isParticipant(participants []bson.ObjectID, userID bson.ObjectID) bool {
	for _, id := range participants {
		if id == userID {
			return true
		}
	}
	return false
}

func buildMessageHistoryPage(rows []model.Message, limit int64) *MessageHistoryResponse {
	hasMore := int64(len(rows)) > limit
	if hasMore {
		rows = rows[:limit]
	}

	items := make([]HistoryMessageItem, 0, len(rows))
	for _, msg := range rows {
		items = append(items, toHistoryMessageItem(msg))
	}

	var nextCursor *string
	if hasMore && len(rows) > 0 {
		last := rows[len(rows)-1]
		encoded := encodeMessageCursor(last.CreatedAt, last.ID)
		nextCursor = &encoded
	}

	return &MessageHistoryResponse{
		Items:      items,
		Limit:      limit,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}
}

func toHistoryMessageItem(msg model.Message) HistoryMessageItem {
	item := HistoryMessageItem{
		MessageID:       msg.ID.Hex(),
		ConversationID:  msg.ConversationID.Hex(),
		SenderID:        msg.SenderID.Hex(),
		MessageType:     msg.MessageType,
		Content:         msg.Content,
		MediaID:         mediaIDString(msg.MediaID),
		DurationSeconds: cloneIntPtr(msg.DurationSeconds),
		Status:          msg.Status,
		CreatedAt:       msg.CreatedAt,
		Cursor:          encodeMessageCursor(msg.CreatedAt, msg.ID),
	}
	if !msg.ReceiverID.IsZero() {
		item.ReceiverID = msg.ReceiverID.Hex()
	}
	if item.MediaID != nil {
		item.URL = mediaURLString(*item.MediaID)
	}
	return item
}

func encodeMessageCursor(createdAt time.Time, id bson.ObjectID) string {
	raw := createdAt.UTC().Format(time.RFC3339Nano) + messageCursorSeparator + id.Hex()
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeMessageCursor(raw string) (*chatrepo.MessageCursor, error) {
	if raw == "" {
		return nil, nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: cursor is invalid", ErrInvalidInput)
	}
	parts := strings.Split(string(decoded), messageCursorSeparator)
	if len(parts) != 2 {
		return nil, fmt.Errorf("%w: cursor is invalid", ErrInvalidInput)
	}
	createdAt, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return nil, fmt.Errorf("%w: cursor is invalid", ErrInvalidInput)
	}
	id, err := bson.ObjectIDFromHex(parts[1])
	if err != nil {
		return nil, fmt.Errorf("%w: cursor is invalid", ErrInvalidInput)
	}
	return &chatrepo.MessageCursor{
		CreatedAt: createdAt.UTC(),
		ID:        id,
	}, nil
}

func parseObjectID(raw, field string) (bson.ObjectID, error) {
	if raw == "" {
		return bson.ObjectID{}, fmt.Errorf("%w: %s is required", ErrInvalidInput, field)
	}
	oid, err := bson.ObjectIDFromHex(raw)
	if err != nil {
		return bson.ObjectID{}, fmt.Errorf("%w: %s must be a valid ObjectID", ErrInvalidInput, field)
	}
	return oid, nil
}

func parseLimit(limitRaw string, defaultLimit, maxLimit int64) (int64, error) {
	limit := defaultLimit
	if limitRaw == "" {
		return limit, nil
	}
	parsed, err := strconv.ParseInt(limitRaw, 10, 64)
	if err != nil || parsed < 1 {
		return 0, fmt.Errorf("%w: limit must be a positive integer", ErrInvalidInput)
	}
	if parsed > maxLimit {
		parsed = maxLimit
	}
	return parsed, nil
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	v := value
	return &v
}

func parsePagination(limitRaw, offsetRaw string) (int64, int64, error) {
	limit := defaultConversationsLimit
	if limitRaw != "" {
		parsed, err := strconv.ParseInt(limitRaw, 10, 64)
		if err != nil || parsed < 1 {
			return 0, 0, fmt.Errorf("%w: limit must be a positive integer", ErrInvalidInput)
		}
		if parsed > maxConversationsLimit {
			parsed = maxConversationsLimit
		}
		limit = parsed
	}

	offset := int64(0)
	if offsetRaw != "" {
		parsed, err := strconv.ParseInt(offsetRaw, 10, 64)
		if err != nil || parsed < 0 {
			return 0, 0, fmt.Errorf("%w: offset must be a non-negative integer", ErrInvalidInput)
		}
		offset = parsed
	}
	return limit, offset, nil
}

func normalizeMessageContent(content string) (string, error) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return "", fmt.Errorf("%w: content is required", ErrInvalidInput)
	}
	if utf8.RuneCountInString(trimmed) > maxMessageContentLength {
		return "", fmt.Errorf("%w: content must be at most %d characters", ErrInvalidInput, maxMessageContentLength)
	}
	return trimmed, nil
}

func otherParticipant(participants []bson.ObjectID, senderID bson.ObjectID) (bson.ObjectID, bool) {
	var receiver bson.ObjectID
	foundSender := false
	for _, id := range participants {
		if id == senderID {
			foundSender = true
			continue
		}
		receiver = id
	}
	if !foundSender || receiver.IsZero() {
		return bson.ObjectID{}, false
	}
	return receiver, true
}

func toConversationResponse(conv *model.Conversation, created bool) *ConversationResponse {
	participants := make([]string, 0, len(conv.Participants))
	for _, id := range conv.Participants {
		participants = append(participants, id.Hex())
	}
	return &ConversationResponse{
		ID:            conv.ID.Hex(),
		Type:          conv.Type,
		Participants:  participants,
		CreatedAt:     conv.CreatedAt,
		UpdatedAt:     conv.UpdatedAt,
		LastMessageAt: conv.LastMessageAt,
		Created:       created,
		CanMessage:    true,
	}
}

func toMessageResponse(msg *model.Message) *MessageResponse {
	resp := &MessageResponse{
		ID:              msg.ID.Hex(),
		ConversationID:  msg.ConversationID.Hex(),
		SenderID:        msg.SenderID.Hex(),
		MessageType:     msg.MessageType,
		Content:         msg.Content,
		MediaID:         mediaIDString(msg.MediaID),
		DurationSeconds: cloneIntPtr(msg.DurationSeconds),
		Status:          msg.Status,
		CreatedAt:       msg.CreatedAt,
		UpdatedAt:       msg.UpdatedAt,
	}
	if !msg.ReceiverID.IsZero() {
		resp.ReceiverID = msg.ReceiverID.Hex()
	}
	if resp.MediaID != nil {
		resp.URL = mediaURLString(*resp.MediaID)
	}
	return resp
}

func mediaIDString(id *bson.ObjectID) *string {
	if id == nil || id.IsZero() {
		return nil
	}
	v := id.Hex()
	return &v
}

func mediaURLString(mediaID string) *string {
	if mediaID == "" {
		return nil
	}
	v := "/api/v1/media/" + mediaID
	return &v
}

func cloneIntPtr(v *int) *int {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}
