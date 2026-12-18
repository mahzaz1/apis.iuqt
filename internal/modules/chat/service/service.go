package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	authmodel "apis.iuqt/internal/modules/auth/model"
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
	defaultSearchLimit        = int64(20)
	maxSearchLimit            = int64(100)
	minSearchQueryLength      = 1
	maxSearchQueryLength      = 100
	defaultAroundBefore       = int64(40)
	defaultAroundAfter        = int64(20)
	maxAroundSide             = int64(100)
	maxReadMessageIDs         = 100
	maxDeleteMessageIDs       = 100
	messageCursorSeparator    = "|"
	// messageEditWindow is how long after send a text message may still be edited.
	messageEditWindow = 5 * time.Minute
	// messageDeleteForEveryoneWindow is how long after send the sender may delete for everyone.
	messageDeleteForEveryoneWindow = 5 * time.Minute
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
	EnsureSelfConversation(ctx context.Context, userID bson.ObjectID) (*model.Conversation, bool, error)
	ClearLastMessageAt(ctx context.Context, conversationID bson.ObjectID) error
	CreateGroupConversation(ctx context.Context, conv *model.Conversation) (*model.Conversation, error)
	UpdateGroupMeta(ctx context.Context, conversationID bson.ObjectID, name, description *string, imageMediaID *bson.ObjectID, clearImage bool) (*model.Conversation, error)
	ReplaceGroupMembership(ctx context.Context, conversationID bson.ObjectID, participants []bson.ObjectID, members []model.GroupMember, active bool) (*model.Conversation, error)
	SetGroupMemberNickname(ctx context.Context, conversationID, userID bson.ObjectID, nickname string) (*model.Conversation, error)
	FindConversationByID(ctx context.Context, id bson.ObjectID) (*model.Conversation, error)
	AreFriends(ctx context.Context, userA, userB bson.ObjectID) (bool, error)
	SaveMessage(ctx context.Context, msg *model.Message) (*model.Message, error)
	SaveGroupMessage(ctx context.Context, msg *model.Message, recipientIDs []bson.ObjectID) (*model.Message, error)
	UpdateLastMessageAt(ctx context.Context, conversationID bson.ObjectID, at time.Time) error
	MarkMessageDelivered(ctx context.Context, messageID bson.ObjectID, at time.Time) (*model.Message, bool, error)
	MarkGroupReceiptDelivered(ctx context.Context, messageID, userID bson.ObjectID, deliveredAt time.Time) (*model.MessageReceipt, bool, error)
	FindMessagesByIDs(ctx context.Context, ids []bson.ObjectID) ([]model.Message, error)
	FindReceiptsByMessageIDsForUser(ctx context.Context, userID bson.ObjectID, messageIDs []bson.ObjectID) (map[string]model.MessageReceipt, error)
	AggregateOutgoingGroupStatuses(ctx context.Context, messageIDs []bson.ObjectID) (map[string]string, error)
	MarkMessagesRead(ctx context.Context, conversationID, receiverID bson.ObjectID, messageIDs []bson.ObjectID, readAt time.Time) ([]bson.ObjectID, error)
	MarkGroupReceiptsRead(ctx context.Context, conversationID, readerID bson.ObjectID, messageIDs []bson.ObjectID, readAt time.Time) ([]bson.ObjectID, error)
	MarkMessagesDeletedForUser(ctx context.Context, conversationID, userID bson.ObjectID, messageIDs []bson.ObjectID, deletedAt time.Time) error
	MarkMessagesDeletedForEveryone(ctx context.Context, conversationID, senderID bson.ObjectID, messageIDs []bson.ObjectID, deletedAt time.Time) error
	UpdateMessageContent(ctx context.Context, conversationID, messageID, senderID bson.ObjectID, content string, editedAt time.Time) (*model.Message, error)
	MarkAllMessagesDeletedForUser(ctx context.Context, conversationID, userID bson.ObjectID, deletedAt time.Time) error
	HideConversationForUser(ctx context.Context, conversationID, userID bson.ObjectID) error
	ClearConversationHiddenForUsers(ctx context.Context, conversationID bson.ObjectID, userIDs []bson.ObjectID) error
	CountUnreadInConversation(ctx context.Context, receiverID, conversationID bson.ObjectID) (int64, error)
	CountGroupUnreadInConversation(ctx context.Context, userID, conversationID bson.ObjectID) (int64, error)
	CountUnreadTotal(ctx context.Context, receiverID bson.ObjectID) (int64, error)
	CountGroupUnreadTotal(ctx context.Context, userID bson.ObjectID) (int64, error)
	ListConversationsByUser(ctx context.Context, userID bson.ObjectID, limit, offset int64, archivedOnly bool) ([]chatrepo.ListedConversation, int64, error)
	FindLatestMessagesByConversationIDs(ctx context.Context, conversationIDs []bson.ObjectID, viewerID bson.ObjectID) (map[string]*model.Message, error)
	CountUnreadByConversations(ctx context.Context, receiverID bson.ObjectID, conversationIDs []bson.ObjectID) (map[string]int64, error)
	CountGroupUnreadByConversations(ctx context.Context, userID bson.ObjectID, conversationIDs []bson.ObjectID) (map[string]int64, error)
	FriendIDsAmong(ctx context.Context, userID bson.ObjectID, otherIDs []bson.ObjectID) (map[string]bool, error)
	ListMessagesByConversationAfter(ctx context.Context, conversationID bson.ObjectID, viewerID bson.ObjectID, after *chatrepo.MessageCursor, limit int64) ([]model.Message, error)
	ListMessagesByConversationBefore(ctx context.Context, conversationID bson.ObjectID, viewerID bson.ObjectID, before *chatrepo.MessageCursor, limit int64) ([]model.Message, error)
	SearchMessagesInConversation(ctx context.Context, conversationID bson.ObjectID, viewerID bson.ObjectID, filter chatrepo.MessageSearchFilter) ([]model.Message, error)
	ListConversationMediaByTypes(ctx context.Context, conversationID bson.ObjectID, viewerID bson.ObjectID, messageTypes []string, before *chatrepo.MessageCursor, limit int64) ([]model.Message, error)
	CountConversationMediaByTypes(ctx context.Context, conversationID bson.ObjectID, viewerID bson.ObjectID, messageTypes []string) (int64, error)
	ListConversationLinkMessages(ctx context.Context, conversationID bson.ObjectID, viewerID bson.ObjectID, before *chatrepo.MessageCursor, limit int64) ([]model.Message, error)
	CountConversationLinkMessages(ctx context.Context, conversationID bson.ObjectID, viewerID bson.ObjectID) (int64, error)
	UserTouchedGroup(ctx context.Context, userID, conversationID bson.ObjectID) (bool, error)
	EnsureSoftLeftGroupMember(ctx context.Context, conversationID, userID bson.ObjectID) (*model.Conversation, error)
	SetConversationArchived(ctx context.Context, userID, conversationID bson.ObjectID, archived bool) error
	SetConversationPinned(ctx context.Context, userID, conversationID bson.ObjectID, pinned bool) error
	GetConversationUserFlags(ctx context.Context, userID, conversationID bson.ObjectID) (chatrepo.ConversationUserFlags, error)
	ReplacePinnedMessages(ctx context.Context, conversationID bson.ObjectID, pins []model.PinnedMessage) error
	SweepExpiredPinnedMessages(ctx context.Context, now time.Time) ([]chatrepo.ExpiredPinnedRemoval, error)
	StarMessage(ctx context.Context, userID, conversationID, messageID bson.ObjectID, starredAt time.Time) (*model.StarredMessage, error)
	UnstarMessage(ctx context.Context, userID, messageID bson.ObjectID) (bool, error)
	ListStarredMessageIDsAmong(ctx context.Context, userID bson.ObjectID, messageIDs []bson.ObjectID) (map[string]bool, error)
	ListStarredMessages(ctx context.Context, userID bson.ObjectID, conversationID *bson.ObjectID, limit, offset int64) ([]model.StarredMessage, int64, error)
	DeleteStarsForUserMessages(ctx context.Context, userID bson.ObjectID, messageIDs []bson.ObjectID) error
	DeleteStarsForUserConversation(ctx context.Context, userID, conversationID bson.ObjectID) error
}

// NicknameLookup loads private contact nicknames for the viewing user.
type NicknameLookup interface {
	NicknamesAmong(ctx context.Context, ownerID bson.ObjectID, targetIDs []bson.ObjectID) (map[string]string, error)
	GetContactNickname(ctx context.Context, ownerID, targetID bson.ObjectID) (string, error)
	FindBlockDirection(ctx context.Context, actorID, otherID bson.ObjectID) (blockedByMe, blockedByOther bool, err error)
	AreFriends(ctx context.Context, userA, userB bson.ObjectID) (bool, error)
	FindPendingRequest(ctx context.Context, senderID, receiverID bson.ObjectID) (requestID string, found bool, err error)
}

// UserLookup loads user profiles for message senders and shared contacts.
type UserLookup interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*authmodel.User, error)
	FindByIDs(ctx context.Context, ids []bson.ObjectID) ([]*authmodel.User, error)
}

// Service holds chat business logic.
type Service struct {
	chat      ChatStore
	users     UserLookup
	online    OnlineChecker
	media     MediaLookup
	nicknames NicknameLookup
}

// New creates a chat service. online, media, and nicknames may be nil when unused.
func New(chat ChatStore, users UserLookup, online OnlineChecker, media MediaLookup, nicknames NicknameLookup) *Service {
	return &Service{chat: chat, users: users, online: online, media: media, nicknames: nicknames}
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

	// Opening/starting the chat again un-hides it for the caller.
	if err := s.chat.ClearConversationHiddenForUsers(ctx, conv.ID, []bson.ObjectID{in.SenderID}); err != nil {
		return nil, err
	}

	return toConversationResponse(conv, created), nil
}

// SendTextInput is the authenticated send-text-message command.
type SendTextInput struct {
	SenderID         bson.ObjectID
	ConversationID   string
	Content          string
	ReplyToMessageID string
}

// MessageSender is the public profile of a message author (history + live payloads).
type MessageSender struct {
	UserID       string  `json:"user_id"`
	Username     *string `json:"username"`
	DisplayName  *string `json:"display_name"`
	ProfileImage *string `json:"profile_image"`
}

// MessageReplyPreview is the WhatsApp-style quote shown on a reply message.
type MessageReplyPreview struct {
	MessageID   string         `json:"message_id"`
	SenderID    string         `json:"sender_id"`
	Sender      *MessageSender `json:"sender,omitempty"`
	MessageType string         `json:"message_type"`
	Content     string         `json:"content"`
	MediaID     *string        `json:"media_id,omitempty"`
	URL         *string        `json:"url,omitempty"`
	Deleted     bool           `json:"deleted"`
}

// MessageResponse is the API representation of a chat message.
type MessageResponse struct {
	ID               string               `json:"id"`
	ConversationID   string               `json:"conversation_id"`
	SenderID         string               `json:"sender_id"`
	Sender           *MessageSender       `json:"sender,omitempty"`
	ReceiverID       string               `json:"receiver_id,omitempty"`
	MessageType      string               `json:"message_type"`
	Content          string               `json:"content"`
	MediaID          *string              `json:"media_id,omitempty"`
	URL              *string              `json:"url,omitempty"`
	Filename         *string              `json:"filename,omitempty"`
	MIMEType         *string              `json:"mime_type,omitempty"`
	FileSize         *int64               `json:"file_size,omitempty"`
	DurationSeconds  *int                 `json:"duration_seconds,omitempty"`
	ReplyToMessageID *string              `json:"reply_to_message_id,omitempty"`
	ReplyTo          *MessageReplyPreview `json:"reply_to,omitempty"`
	SharedContact    *SharedContactView   `json:"shared_contact,omitempty"`
	Status           string               `json:"status"`
	// Deleted is true when the sender removed this message for everyone (tombstone).
	Deleted bool `json:"deleted"`
	// Edited is true when the sender changed the text content after send.
	Edited    bool       `json:"edited"`
	EditedAt  *time.Time `json:"edited_at,omitempty"`
	// Forwarded is true when this message was forwarded (WhatsApp-style).
	Forwarded bool `json:"forwarded"`
	// ForwardedManyTimes is true when the forward chain is long (count >= 5).
	ForwardedManyTimes bool `json:"forwarded_many_times"`
	// Starred is true when the authenticated viewer starred this message (private).
	Starred   bool      `json:"starred,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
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

	replyToID, err := s.resolveReplyToMessageID(ctx, conversationID, in.SenderID, in.ReplyToMessageID)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	msg := &model.Message{
		ConversationID:   conversationID,
		SenderID:         in.SenderID,
		MessageType:      model.MessageTypeText,
		Content:          content,
		ReplyToMessageID: replyToID,
		Status:           model.MessageStatusSent,
		CreatedAt:        now,
		UpdatedAt:        now,
	}

	saved, err := s.persistMessage(ctx, conv, msg)
	if err != nil {
		return nil, err
	}
	return s.messageResponseWithSender(ctx, saved, conv)
}

// SendMediaInput is the authenticated send-media-message command (image, video, or audio).
type SendMediaInput struct {
	SenderID         bson.ObjectID
	ConversationID   string
	MediaID          string
	Type             string
	DurationSeconds  *int
	ReplyToMessageID string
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

// SendDocumentInput is the authenticated send-document-message command.
type SendDocumentInput = SendMediaInput

// SendDocumentMessage saves a document message that references previously uploaded media.
func (s *Service) SendDocumentMessage(ctx context.Context, in SendDocumentInput) (*MessageResponse, error) {
	in.Type = model.MessageTypeDocument
	return s.SendMediaMessage(ctx, in)
}

// SendMediaMessage saves an image, video, audio, or document message that references previously uploaded media.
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

	replyToID, err := s.resolveReplyToMessageID(ctx, conversationID, in.SenderID, in.ReplyToMessageID)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	mediaRef := media.ID
	msg := &model.Message{
		ConversationID:   conversationID,
		SenderID:         in.SenderID,
		MessageType:      msgType,
		Content:          "",
		MediaID:          &mediaRef,
		DurationSeconds:  duration,
		ReplyToMessageID: replyToID,
		Status:           model.MessageStatusSent,
		CreatedAt:        now,
		UpdatedAt:        now,
	}

	saved, err := s.persistMessage(ctx, conv, msg)
	if err != nil {
		return nil, err
	}
	return s.messageResponseWithSender(ctx, saved, conv)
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
	case model.ConversationTypeSelf:
		// Notes-to-self: no peer, no friendship check, no receiver/unread.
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
	// New activity un-hides the chat for anyone who deleted it for themselves.
	if err := s.chat.ClearConversationHiddenForUsers(ctx, conv.ID, conv.Participants); err != nil {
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
	case model.ConversationTypeSelf:
		if !isParticipant(conv.Participants, senderID) {
			return ErrForbidden
		}
		if len(conv.Participants) != 1 || conv.Participants[0] != senderID {
			return fmt.Errorf("%w: self conversation must belong to the sender only", ErrInvalidInput)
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
	case model.MessageTypeDocument:
		return mediamodel.CategoryDocument, nil
	default:
		return "", fmt.Errorf("%w: type must be %q, %q, %q, or %q", ErrInvalidInput, model.MessageTypeImage, model.MessageTypeVideo, model.MessageTypeAudio, model.MessageTypeDocument)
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
	ID                 string               `json:"id"`
	ConversationID     string               `json:"conversation_id"`
	SenderID           string               `json:"sender_id"`
	Sender             *MessageSender       `json:"sender,omitempty"`
	ReceiverID         string               `json:"receiver_id,omitempty"`
	MessageType        string               `json:"message_type"`
	Content            string               `json:"content"`
	MediaID            *string              `json:"media_id,omitempty"`
	URL                *string              `json:"url,omitempty"`
	DurationSeconds    *int                 `json:"duration_seconds,omitempty"`
	ReplyToMessageID   *string              `json:"reply_to_message_id,omitempty"`
	ReplyTo            *MessageReplyPreview `json:"reply_to,omitempty"`
	SharedContact      *SharedContactView   `json:"shared_contact,omitempty"`
	Status             string               `json:"status"`
	Forwarded          bool                 `json:"forwarded,omitempty"`
	ForwardedManyTimes bool                 `json:"forwarded_many_times,omitempty"`
	CreatedAt          time.Time            `json:"created_at"`
	UpdatedAt          time.Time            `json:"updated_at"`
	UnreadCount        int64                `json:"unread_count"`
	Cursor             string               `json:"cursor"`
}

// MarkReadInput is the authenticated mark-messages-read command.
type MarkReadInput struct {
	ReaderID       bson.ObjectID
	ConversationID string
	MessageIDs     []string
}

// MarkDeliveredInput is the authenticated client delivery-ack command
// (WhatsApp-style: device confirms receipt; push alone never marks delivered).
type MarkDeliveredInput struct {
	RecipientID    bson.ObjectID
	ConversationID string
	MessageIDs     []string
}

// LookupReceiptStatusInput is the sender reconnect reconciliation request (B5).
type LookupReceiptStatusInput struct {
	SenderID       bson.ObjectID
	ConversationID string
	MessageIDs     []string
}

// OutgoingReceiptStatus is authoritative status for one outgoing message.
type OutgoingReceiptStatus struct {
	MessageID   string     `json:"message_id"`
	Status      string     `json:"status"`
	DeliveredAt *time.Time `json:"delivered_at,omitempty"`
	ReadAt      *time.Time `json:"read_at,omitempty"`
}

// ReceiptStatusResponse is returned by batched outgoing receipt lookup.
type ReceiptStatusResponse struct {
	ConversationID string                   `json:"conversation_id"`
	Items          []OutgoingReceiptStatus  `json:"items"`
}

// DeliveredBatchReceipt is returned after a client delivery ack (HTTP/WS).
// MessageIDs lists only messages that transitioned sent → delivered.
type DeliveredBatchReceipt struct {
	ConversationID string    `json:"conversation_id"`
	MessageIDs     []string  `json:"message_ids"`
	DeliveredAt    time.Time `json:"delivered_at"`
	UserID         string    `json:"user_id,omitempty"`
	Items          []DeliveredReceipt `json:"-"`
}

// DeleteMessagesInput is the authenticated delete command (for me or for everyone).
type DeleteMessagesInput struct {
	UserID         bson.ObjectID
	ConversationID string
	MessageIDs     []string
	// ForEveryone deletes the caller's own messages for all participants (tombstone).
	ForEveryone bool
}

// DeleteMessagesResult is returned after delete-for-me or delete-for-everyone.
type DeleteMessagesResult struct {
	ConversationID string    `json:"conversation_id"`
	MessageIDs     []string  `json:"message_ids"`
	DeletedAt      time.Time `json:"deleted_at"`
	UserID         string    `json:"user_id"`
	ForEveryone    bool      `json:"for_everyone"`
	// ParticipantIDs are conversation participants to notify (for_everyone only).
	ParticipantIDs []string `json:"-"`
	// PinDrop is set when delete-for-everyone cleared shared pins.
	PinDrop *PinMessageResult `json:"-"`
}

// DeleteMessages hides messages for the caller only, or deletes the caller's own
// messages for everyone when ForEveryone is true.
// Idempotent for both modes.
func (s *Service) DeleteMessages(ctx context.Context, in DeleteMessagesInput) (*DeleteMessagesResult, error) {
	conversationID, err := parseObjectID(in.ConversationID, "conversation_id")
	if err != nil {
		return nil, err
	}
	if len(in.MessageIDs) == 0 {
		return nil, fmt.Errorf("%w: message_ids is required", ErrInvalidInput)
	}
	if len(in.MessageIDs) > maxDeleteMessageIDs {
		return nil, fmt.Errorf("%w: message_ids must contain at most %d items", ErrInvalidInput, maxDeleteMessageIDs)
	}

	messageIDs, err := parseUniqueObjectIDs(in.MessageIDs, "message_ids")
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

	messages, err := s.chat.FindMessagesByIDs(ctx, messageIDs)
	if err != nil {
		return nil, err
	}
	if len(messages) != len(messageIDs) {
		return nil, ErrMessageNotFound
	}
	if err := validateMessagesForDelete(conversationID, messages); err != nil {
		return nil, err
	}

	deletedAt := time.Now().UTC()
	ids := make([]string, 0, len(messageIDs))
	for _, id := range messageIDs {
		ids = append(ids, id.Hex())
	}

	if in.ForEveryone {
		if err := validateMessagesOwnedBySender(in.UserID, messages); err != nil {
			return nil, err
		}
		if err := validateMessagesWithinDeleteForEveryoneWindow(messages, deletedAt); err != nil {
			return nil, err
		}
		if err := s.chat.MarkMessagesDeletedForEveryone(ctx, conversationID, in.UserID, messageIDs, deletedAt); err != nil {
			if errors.Is(err, chatrepo.ErrMessageNotFound) {
				return nil, fmt.Errorf("%w: messages can only be deleted for everyone within 5 minutes", ErrForbidden)
			}
			return nil, err
		}
		pinDrop, err := s.dropPinsForDeletedMessages(ctx, conv, messageIDs)
		if err != nil {
			return nil, err
		}
		participants := make([]string, 0, len(conv.Participants))
		for _, id := range conv.Participants {
			participants = append(participants, id.Hex())
		}
		return &DeleteMessagesResult{
			ConversationID: conversationID.Hex(),
			MessageIDs:     ids,
			DeletedAt:      deletedAt,
			UserID:         in.UserID.Hex(),
			ForEveryone:    true,
			ParticipantIDs: participants,
			PinDrop:        pinDrop,
		}, nil
	}

	if err := s.chat.MarkMessagesDeletedForUser(ctx, conversationID, in.UserID, messageIDs, deletedAt); err != nil {
		return nil, err
	}
	_ = s.chat.DeleteStarsForUserMessages(ctx, in.UserID, messageIDs)
	return &DeleteMessagesResult{
		ConversationID: conversationID.Hex(),
		MessageIDs:     ids,
		DeletedAt:      deletedAt,
		UserID:         in.UserID.Hex(),
	}, nil
}

// DeleteMessagesForMe is kept for older call sites; prefer DeleteMessages.
func (s *Service) DeleteMessagesForMe(ctx context.Context, in DeleteMessagesInput) (*DeleteMessagesResult, error) {
	in.ForEveryone = false
	return s.DeleteMessages(ctx, in)
}

func validateMessagesForDelete(conversationID bson.ObjectID, messages []model.Message) error {
	for _, msg := range messages {
		if msg.ConversationID != conversationID {
			return fmt.Errorf("%w: message does not belong to this conversation", ErrInvalidInput)
		}
	}
	return nil
}

func validateMessagesOwnedBySender(senderID bson.ObjectID, messages []model.Message) error {
	for _, msg := range messages {
		if msg.SenderID != senderID {
			return fmt.Errorf("%w: only your own messages can be deleted for everyone", ErrForbidden)
		}
	}
	return nil
}

func validateMessagesWithinDeleteForEveryoneWindow(messages []model.Message, now time.Time) error {
	now = now.UTC()
	for _, msg := range messages {
		if now.Sub(msg.CreatedAt.UTC()) > messageDeleteForEveryoneWindow {
			return fmt.Errorf("%w: messages can only be deleted for everyone within 5 minutes", ErrForbidden)
		}
	}
	return nil
}

func messageDeletedForEveryone(msg model.Message) bool {
	return msg.DeletedForEveryoneAt != nil
}

// EditMessageInput is the authenticated edit-own-text-message command.
type EditMessageInput struct {
	SenderID       bson.ObjectID
	ConversationID string
	MessageID      string
	Content        string
}

// EditMessageResult is the edited message plus participants to notify over the socket.
type EditMessageResult struct {
	*MessageResponse
	ParticipantIDs []string `json:"-"`
}

// EditMessage updates the content of a text message owned by the caller.
// Media messages and delete-for-everyone tombstones cannot be edited.
func (s *Service) EditMessage(ctx context.Context, in EditMessageInput) (*EditMessageResult, error) {
	conversationID, err := parseObjectID(in.ConversationID, "conversation_id")
	if err != nil {
		return nil, err
	}
	messageID, err := parseObjectID(in.MessageID, "message_id")
	if err != nil {
		return nil, err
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

	messages, err := s.chat.FindMessagesByIDs(ctx, []bson.ObjectID{messageID})
	if err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, ErrMessageNotFound
	}
	msg := messages[0]
	if msg.ConversationID != conversationID {
		return nil, fmt.Errorf("%w: message does not belong to this conversation", ErrInvalidInput)
	}
	if msg.SenderID != in.SenderID {
		return nil, fmt.Errorf("%w: only your own messages can be edited", ErrForbidden)
	}
	if messageDeletedForEveryone(msg) || messageDeletedFor(msg, in.SenderID) {
		return nil, ErrMessageNotFound
	}
	if msg.MessageType != model.MessageTypeText {
		return nil, fmt.Errorf("%w: only text messages can be edited", ErrInvalidInput)
	}
	editedAt := time.Now().UTC()
	if editedAt.Sub(msg.CreatedAt.UTC()) > messageEditWindow {
		return nil, fmt.Errorf("%w: messages can only be edited within 5 minutes", ErrForbidden)
	}

	updated, err := s.chat.UpdateMessageContent(ctx, conversationID, messageID, in.SenderID, content, editedAt)
	if err != nil {
		if errors.Is(err, chatrepo.ErrMessageNotFound) {
			return nil, ErrMessageNotFound
		}
		return nil, err
	}
	resp, err := s.messageResponseWithSender(ctx, updated, conv)
	if err != nil {
		return nil, err
	}
	participants := make([]string, 0, len(conv.Participants))
	for _, id := range conv.Participants {
		participants = append(participants, id.Hex())
	}
	return &EditMessageResult{
		MessageResponse: resp,
		ParticipantIDs:  participants,
	}, nil
}

// DeleteConversationResult is returned after a chat is hidden for the caller only.
type DeleteConversationResult struct {
	ConversationID string    `json:"conversation_id"`
	DeletedAt      time.Time `json:"deleted_at"`
	UserID         string    `json:"user_id"`
}

// DeleteConversationForMe hides a private or group chat for the authenticated user only.
// Existing messages are also hidden for that user. Other participants are unaffected.
// A later new message clears the hide so the chat can reappear in their inbox.
//
// Self (notes) chats cannot be removed from the inbox: messages are cleared for the
// owner, but the conversation document stays listed.
func (s *Service) DeleteConversationForMe(ctx context.Context, userID bson.ObjectID, conversationIDRaw string) (*DeleteConversationResult, error) {
	conversationID, err := parseObjectID(conversationIDRaw, "conversation_id")
	if err != nil {
		return nil, err
	}

	conv, err := s.chat.FindConversationByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if conv, err = s.authorizeConversationAccess(ctx, conv, userID); err != nil {
		return nil, err
	}

	deletedAt := time.Now().UTC()
	if err := s.chat.MarkAllMessagesDeletedForUser(ctx, conversationID, userID, deletedAt); err != nil {
		return nil, err
	}
	_ = s.chat.DeleteStarsForUserConversation(ctx, userID, conversationID)
	if conv.Type == model.ConversationTypeSelf {
		if err := s.chat.ClearLastMessageAt(ctx, conversationID); err != nil {
			return nil, err
		}
	} else if err := s.chat.HideConversationForUser(ctx, conversationID, userID); err != nil {
		return nil, err
	}

	return &DeleteConversationResult{
		ConversationID: conversationID.Hex(),
		DeletedAt:      deletedAt,
		UserID:         userID.Hex(),
	}, nil
}

// EnsureSelfConversation creates the permanent notes-to-self chat if missing.
// Called after registration and as a list backfill for existing accounts.
func (s *Service) EnsureSelfConversation(ctx context.Context, userID bson.ObjectID) error {
	if userID.IsZero() {
		return fmt.Errorf("%w: user id is required", ErrInvalidInput)
	}
	_, _, err := s.chat.EnsureSelfConversation(ctx, userID)
	return err
}

// MarkMessagesDelivered acknowledges receipt of messages on the recipient's device.
// Used after offline sync / push open / history catch-up. Idempotent.
// Does not mark read. Never called merely because a push was sent.
func (s *Service) MarkMessagesDelivered(ctx context.Context, in MarkDeliveredInput) (*DeliveredBatchReceipt, error) {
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
	if conv, err = s.authorizeConversationAccess(ctx, conv, in.RecipientID); err != nil {
		return nil, err
	}

	messages, err := s.chat.FindMessagesByIDs(ctx, messageIDs)
	if err != nil {
		return nil, err
	}
	if len(messages) != len(messageIDs) {
		return nil, ErrMessageNotFound
	}

	deliveredAt := time.Now().UTC()
	out := &DeliveredBatchReceipt{
		ConversationID: conversationID.Hex(),
		DeliveredAt:    deliveredAt,
		UserID:         in.RecipientID.Hex(),
		MessageIDs:     make([]string, 0, len(messageIDs)),
		Items:          make([]DeliveredReceipt, 0, len(messageIDs)),
	}

	if conv.Type == model.ConversationTypeGroup {
		if _, err := validateGroupMessagesForRead(in.RecipientID, conversationID, messages); err != nil {
			return nil, err
		}
		for _, msg := range messages {
			updated, changed, err := s.chat.MarkGroupReceiptDelivered(ctx, msg.ID, in.RecipientID, deliveredAt)
			if err != nil {
				return nil, err
			}
			if !changed || updated == nil {
				continue
			}
			idHex := msg.ID.Hex()
			out.MessageIDs = append(out.MessageIDs, idHex)
			out.Items = append(out.Items, DeliveredReceipt{
				ConversationID: conversationID.Hex(),
				MessageID:      idHex,
				DeliveredAt:    deliveredAt,
				UserID:         in.RecipientID.Hex(),
				SenderID:       msg.SenderID.Hex(),
				Changed:        true,
			})
		}
		return out, nil
	}

	if _, err := validateMessagesForRead(in.RecipientID, conversationID, messages); err != nil {
		return nil, err
	}
	for _, msg := range messages {
		updated, changed, err := s.chat.MarkMessageDelivered(ctx, msg.ID, deliveredAt)
		if err != nil {
			return nil, err
		}
		if !changed || updated == nil {
			continue
		}
		idHex := updated.ID.Hex()
		out.MessageIDs = append(out.MessageIDs, idHex)
		out.Items = append(out.Items, DeliveredReceipt{
			ConversationID: updated.ConversationID.Hex(),
			MessageID:      idHex,
			DeliveredAt:    deliveredAt,
			UserID:         updated.ReceiverID.Hex(),
			SenderID:       updated.SenderID.Hex(),
			Changed:        true,
		})
	}
	return out, nil
}

// LookupOutgoingReceiptStatus returns authoritative delivery/read state for the
// caller's own outgoing messages. Used on sender reconnect when live receipt
// events were missed (B5). Missing or non-owned IDs are omitted, not errors.
func (s *Service) LookupOutgoingReceiptStatus(ctx context.Context, in LookupReceiptStatusInput) (*ReceiptStatusResponse, error) {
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
	if conv, err = s.authorizeConversationAccess(ctx, conv, in.SenderID); err != nil {
		return nil, err
	}

	messages, err := s.chat.FindMessagesByIDs(ctx, messageIDs)
	if err != nil {
		return nil, err
	}

	out := &ReceiptStatusResponse{
		ConversationID: conversationID.Hex(),
		Items:          make([]OutgoingReceiptStatus, 0, len(messages)),
	}

	outgoing := make([]model.Message, 0, len(messages))
	outgoingIDs := make([]bson.ObjectID, 0, len(messages))
	for _, msg := range messages {
		if msg.ConversationID != conversationID {
			continue
		}
		if msg.SenderID != in.SenderID {
			continue
		}
		outgoing = append(outgoing, msg)
		outgoingIDs = append(outgoingIDs, msg.ID)
	}
	if len(outgoing) == 0 {
		return out, nil
	}

	if conv.Type == model.ConversationTypeGroup {
		aggregates, err := s.chat.AggregateOutgoingGroupStatuses(ctx, outgoingIDs)
		if err != nil {
			return nil, err
		}
		for _, msg := range outgoing {
			status := model.MessageStatusSent
			if st, ok := aggregates[msg.ID.Hex()]; ok && st != "" {
				status = st
			}
			out.Items = append(out.Items, OutgoingReceiptStatus{
				MessageID: msg.ID.Hex(),
				Status:    status,
			})
		}
		return out, nil
	}

	for _, msg := range outgoing {
		status := msg.Status
		if status == "" {
			status = model.MessageStatusSent
		}
		out.Items = append(out.Items, OutgoingReceiptStatus{
			MessageID:   msg.ID.Hex(),
			Status:      status,
			DeliveredAt: msg.DeliveredAt,
			ReadAt:      msg.ReadAt,
		})
	}
	return out, nil
}

// MarkMessageDelivered upgrades a private message from sent to delivered when the
// recipient device confirmed receipt (client ACK). Never call this
// solely because a WebSocket frame was enqueued or because FCM accepted a push.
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
		updatedIDs  []bson.ObjectID
		senderID    bson.ObjectID
		senderIDs   []string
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
	shared := cloneSharedContactView(msg.SharedContact)
	if err := s.applySharedContactFriendFlag(ctx, unreadUser, shared); err != nil {
		return nil, err
	}
	return &MessageNewPayload{
		ID:                 msg.ID,
		ConversationID:     msg.ConversationID,
		SenderID:           msg.SenderID,
		Sender:             msg.Sender,
		ReceiverID:         msg.ReceiverID,
		MessageType:        msg.MessageType,
		Content:            msg.Content,
		MediaID:            msg.MediaID,
		URL:                msg.URL,
		DurationSeconds:    msg.DurationSeconds,
		ReplyToMessageID:   msg.ReplyToMessageID,
		ReplyTo:            msg.ReplyTo,
		SharedContact:      shared,
		Status:             msg.Status,
		Forwarded:          msg.Forwarded,
		ForwardedManyTimes: msg.ForwardedManyTimes,
		CreatedAt:          msg.CreatedAt,
		UpdatedAt:          msg.UpdatedAt,
		UnreadCount:        unreadCount,
		Cursor:             encodeMessageCursor(msg.CreatedAt, messageOID),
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
	Nickname     *string    `json:"nickname,omitempty"`
	ProfileImage *string    `json:"profile_image"`
	Online       bool       `json:"online"`
	LastSeenAt   *time.Time `json:"last_seen_at"` // null while online or never seen
}

// LastMessageSummary is the latest message preview for a conversation list item.
type LastMessageSummary struct {
	MessageID        string               `json:"message_id"`
	Content          string               `json:"content"`
	MessageType      string               `json:"message_type"`
	MediaID          *string              `json:"media_id,omitempty"`
	Filename         *string              `json:"filename,omitempty"`
	MIMEType         *string              `json:"mime_type,omitempty"`
	FileSize         *int64               `json:"file_size,omitempty"`
	DurationSeconds  *int                 `json:"duration_seconds,omitempty"`
	SenderID         string               `json:"sender_id"`
	Sender           *MessageSender       `json:"sender,omitempty"`
	ReplyToMessageID *string              `json:"reply_to_message_id,omitempty"`
	ReplyTo          *MessageReplyPreview `json:"reply_to,omitempty"`
	// Status is delivery state for private messages (sent/delivered/read).
	// Group messages keep the stored message status (usually sent).
	Status string `json:"status,omitempty"`
	// Deleted is true when the last message was removed for everyone.
	Deleted bool `json:"deleted,omitempty"`
	// Edited is true when the last message text was edited by the sender.
	Edited    bool       `json:"edited,omitempty"`
	EditedAt  *time.Time `json:"edited_at,omitempty"`
	Forwarded          bool `json:"forwarded,omitempty"`
	ForwardedManyTimes bool `json:"forwarded_many_times,omitempty"`
	SharedContact      *SharedContactView `json:"shared_contact,omitempty"`
	CreatedAt          time.Time          `json:"created_at"`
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

	// Backfill notes-to-self for accounts created before self-chat existed.
	if err := s.EnsureSelfConversation(ctx, userID); err != nil {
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
	selfNeedsProfile := false
	for _, row := range listed {
		conv := row.Conversation
		conversationIDs = append(conversationIDs, conv.ID)
		switch conv.Type {
		case model.ConversationTypePrivate:
			privateIDs = append(privateIDs, conv.ID)
			if other, ok := otherParticipant(conv.Participants, userID); ok {
				participantIDs = append(participantIDs, other)
			}
		case model.ConversationTypeSelf:
			selfNeedsProfile = true
		case model.ConversationTypeGroup:
			groupIDs = append(groupIDs, conv.ID)
		}
	}
	if selfNeedsProfile {
		participantIDs = append(participantIDs, userID)
	}

	latestByConversation, err := s.chat.FindLatestMessagesByConversationIDs(ctx, conversationIDs, userID)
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
	contactPeerIDs := make([]bson.ObjectID, 0)
	contactPeerSeen := map[string]struct{}{}
	for _, msg := range latestByConversation {
		if msg == nil || msg.SharedContact == nil || msg.SharedContact.UserID.IsZero() {
			continue
		}
		key := msg.SharedContact.UserID.Hex()
		if key == userID.Hex() {
			continue
		}
		if _, ok := contactPeerSeen[key]; ok {
			continue
		}
		contactPeerSeen[key] = struct{}{}
		contactPeerIDs = append(contactPeerIDs, msg.SharedContact.UserID)
	}
	contactFriendsByID := map[string]bool{}
	if len(contactPeerIDs) > 0 {
		contactFriendsByID, err = s.chat.FriendIDsAmong(ctx, userID, contactPeerIDs)
		if err != nil {
			return nil, err
		}
	}
	onlineByUser := s.onlineByIDs(ctx, participantIDs)
	nickByPeer := map[string]string{}
	if s.nicknames != nil && len(participantIDs) > 0 {
		nickByPeer, err = s.nicknames.NicknamesAmong(ctx, userID, participantIDs)
		if err != nil {
			return nil, err
		}
	}

	items := make([]ConversationListItem, 0, len(listed))
	for _, row := range listed {
		conv := row.Conversation
		last := toLastMessageSummary(latestByConversation[conv.ID.Hex()], usersByID)
		if last != nil && last.SharedContact != nil {
			if last.SharedContact.UserID == userID.Hex() {
				last.SharedContact.IsFriend = true
			} else {
				last.SharedContact.IsFriend = contactFriendsByID[last.SharedContact.UserID]
			}
		}
		item := ConversationListItem{
			ConversationID: conv.ID.Hex(),
			Type:           conv.Type,
			LastMessage:    last,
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
			if nick := nickByPeer[otherID.Hex()]; nick != "" {
				participant.Nickname = optionalString(nick)
			}
			item.Participant = &participant
			item.UnreadCount = privateUnread[conv.ID.Hex()]
			item.CanMessage = canMessageByUser[otherID.Hex()]
		case model.ConversationTypeSelf:
			participant := toPublicParticipant(userID, usersByID[userID.Hex()], onlineByUser[userID.Hex()])
			item.Participant = &participant
			item.UnreadCount = 0
			item.CanMessage = true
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
			applyGroupNicknamesToLastMessage(item.LastMessage, conv)
		default:
			continue
		}
		items = append(items, item)
	}

	if err := s.attachLastMessageReplies(ctx, items); err != nil {
		return nil, err
	}
	if err := s.attachLastMessageMediaMeta(ctx, items); err != nil {
		return nil, err
	}

	return &ConversationListResponse{
		Items:  items,
		Limit:  limit,
		Offset: offset,
		Total:  total,
	}, nil
}

// attachLastMessageMediaMeta fills filename/mime/size on document (and other media) previews.
func (s *Service) attachLastMessageMediaMeta(ctx context.Context, items []ConversationListItem) error {
	if s == nil || s.media == nil || len(items) == 0 {
		return nil
	}
	for i := range items {
		last := items[i].LastMessage
		if last == nil || last.Deleted || last.MediaID == nil {
			continue
		}
		oid, err := bson.ObjectIDFromHex(*last.MediaID)
		if err != nil {
			continue
		}
		media, err := s.media.FindByID(ctx, oid)
		if err != nil {
			return err
		}
		if media == nil {
			continue
		}
		if media.OriginalFilename != "" {
			last.Filename = optionalString(media.OriginalFilename)
			if last.MessageType == model.MessageTypeDocument && last.Content == "" {
				last.Content = media.OriginalFilename
			}
		}
		if media.MIMEType != "" {
			last.MIMEType = optionalString(media.MIMEType)
		}
		if media.FileSize > 0 {
			size := media.FileSize
			last.FileSize = &size
		}
	}
	return nil
}

func (s *Service) usersByID(ctx context.Context, ids []bson.ObjectID) (map[string]*authmodel.User, error) {
	if s == nil || s.users == nil || len(ids) == 0 {
		return map[string]*authmodel.User{}, nil
	}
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

func groupNicknameByUser(conv *model.Conversation) map[string]string {
	out := map[string]string{}
	if conv == nil {
		return out
	}
	for _, m := range conv.Members {
		if m.Nickname != "" {
			out[m.UserID.Hex()] = m.Nickname
		}
	}
	return out
}

func applyGroupNicknamesToLastMessage(summary *LastMessageSummary, conv model.Conversation) {
	if summary == nil || summary.Sender == nil {
		return
	}
	nick := groupNicknameByUser(&conv)[summary.SenderID]
	if nick == "" {
		return
	}
	summary.Sender.DisplayName = optionalString(nick)
}

func applyGroupNicknamesToSenders(items []HistoryMessageItem, conv *model.Conversation) {
	nicks := groupNicknameByUser(conv)
	if len(nicks) == 0 {
		return
	}
	for i := range items {
		nick := nicks[items[i].SenderID]
		if nick == "" || items[i].Sender == nil {
			continue
		}
		items[i].Sender.DisplayName = optionalString(nick)
	}
}

func toLastMessageSummary(msg *model.Message, usersByID ...map[string]*authmodel.User) *LastMessageSummary {
	if msg == nil {
		return nil
	}
	status := msg.Status
	if status == "" {
		status = model.MessageStatusSent
	}
	summary := &LastMessageSummary{
		MessageID:        msg.ID.Hex(),
		Content:          msg.Content,
		MessageType:      msg.MessageType,
		MediaID:          mediaIDString(msg.MediaID),
		DurationSeconds:  cloneIntPtr(msg.DurationSeconds),
		SenderID:         msg.SenderID.Hex(),
		ReplyToMessageID: mediaIDString(msg.ReplyToMessageID),
		SharedContact:    toSharedContactView(msg.SharedContact),
		Status:           status,
		CreatedAt:        msg.CreatedAt,
	}
	if messageDeletedForEveryone(*msg) {
		summary.Deleted = true
		summary.Content = ""
		summary.MediaID = nil
		summary.DurationSeconds = nil
		summary.ReplyToMessageID = nil
		summary.ReplyTo = nil
		summary.SharedContact = nil
	} else if msg.EditedAt != nil {
		summary.Edited = true
		summary.EditedAt = msg.EditedAt
	} else if msg.MessageType == model.MessageTypeContact && summary.Content == "" {
		summary.Content = contactPreviewLabel(msg.SharedContact)
	}
	if !summary.Deleted && (msg.Forwarded || msg.ForwardCount > 0) {
		summary.Forwarded = true
		summary.ForwardedManyTimes = forwardedManyTimes(msg.ForwardCount)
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
	MessageID        string               `json:"message_id"`
	ConversationID   string               `json:"conversation_id"`
	SenderID         string               `json:"sender_id"`
	Sender           *MessageSender       `json:"sender,omitempty"`
	ReceiverID       string               `json:"receiver_id,omitempty"`
	MessageType      string               `json:"message_type"`
	Content          string               `json:"content"`
	MediaID          *string              `json:"media_id,omitempty"`
	URL              *string              `json:"url,omitempty"`
	Filename         *string              `json:"filename,omitempty"`
	MIMEType         *string              `json:"mime_type,omitempty"`
	FileSize         *int64               `json:"file_size,omitempty"`
	DurationSeconds  *int                 `json:"duration_seconds,omitempty"`
	ReplyToMessageID *string              `json:"reply_to_message_id,omitempty"`
	ReplyTo          *MessageReplyPreview `json:"reply_to,omitempty"`
	SharedContact    *SharedContactView   `json:"shared_contact,omitempty"`
	Status           string               `json:"status"`
	DeliveredAt      *time.Time           `json:"delivered_at,omitempty"`
	ReadAt           *time.Time           `json:"read_at,omitempty"`
	// Deleted is true when the sender removed this message for everyone.
	Deleted bool `json:"deleted"`
	// Edited is true when the sender changed the text content after send.
	Edited    bool       `json:"edited"`
	EditedAt  *time.Time `json:"edited_at,omitempty"`
	Forwarded          bool      `json:"forwarded"`
	ForwardedManyTimes bool      `json:"forwarded_many_times"`
	// Starred is true when this viewer starred the message (private; peers never see it).
	Starred   bool      `json:"starred,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	Cursor    string    `json:"cursor"`
}

// MessageHistoryResponse is a cursor-paginated message history page.
type MessageHistoryResponse struct {
	Items      []HistoryMessageItem `json:"items"`
	Limit      int64                `json:"limit"`
	NextCursor *string              `json:"next_cursor"`
	HasMore    bool                 `json:"has_more"`
	// Direction is "after" (default / sync) or "before" (older page from a live/jump window).
	Direction string `json:"direction,omitempty"`
	// CanMessage is true when the viewer may send messages in this conversation.
	CanMessage bool `json:"can_message"`
	// Online / LastSeenAt describe the other participant (WhatsApp-style).
	Online     bool       `json:"online"`
	LastSeenAt *time.Time `json:"last_seen_at"`
	// PinnedMessages are shared pins visible to every participant (active only).
	PinnedMessages []PinnedMessageItem `json:"pinned_messages"`
}

// MessageAroundResponse is a tight window of messages around a search/jump target.
type MessageAroundResponse struct {
	Items           []HistoryMessageItem `json:"items"`
	TargetMessageID string               `json:"target_message_id"`
	Before          int64                `json:"before"`
	After           int64                `json:"after"`
	HasMoreBefore   bool                 `json:"has_more_before"`
	HasMoreAfter    bool                 `json:"has_more_after"`
	BeforeCursor    *string              `json:"before_cursor"`
	AfterCursor     *string              `json:"after_cursor"`
	CanMessage      bool                 `json:"can_message"`
	Online          bool                 `json:"online"`
	LastSeenAt      *time.Time           `json:"last_seen_at"`
}

// ListMessageHistoryInput is the authenticated message-history query.
type ListMessageHistoryInput struct {
	UserID         bson.ObjectID
	ConversationID string
	LimitRaw       string
	CursorRaw      string
	// DirectionRaw is "before" | "after" | "latest". Empty defaults to after (sync-compatible).
	DirectionRaw string
}

// ListMessagesAroundInput jumps to a message without scanning the full history.
type ListMessagesAroundInput struct {
	UserID         bson.ObjectID
	ConversationID string
	MessageID      string
	BeforeRaw      string
	AfterRaw       string
}

// ListMessageHistory returns chronological messages for a conversation the user belongs to.
//
// Directions:
//   - after (default): messages at/after cursor ascending — offline sync / catch-up
//   - before: older page than cursor (or latest page when cursor empty)
//   - latest: alias for before with empty cursor (chat UI initial load)
func (s *Service) ListMessageHistory(ctx context.Context, in ListMessageHistoryInput) (*MessageHistoryResponse, error) {
	conversationID, err := parseObjectID(in.ConversationID, "conversation_id")
	if err != nil {
		return nil, err
	}

	limit, err := parseLimit(in.LimitRaw, defaultMessagesLimit, maxMessagesLimit)
	if err != nil {
		return nil, err
	}

	direction, err := normalizeHistoryDirection(in.DirectionRaw)
	if err != nil {
		return nil, err
	}

	cursor, err := decodeMessageCursor(in.CursorRaw)
	if err != nil {
		return nil, err
	}
	if direction == "after" && in.CursorRaw == "" {
		// Keep legacy sync semantics: empty cursor + after = from the beginning.
	}
	if direction == "latest" {
		direction = "before"
		cursor = nil
	}

	conv, err := s.chat.FindConversationByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if conv, err = s.authorizeConversationAccess(ctx, conv, in.UserID); err != nil {
		return nil, err
	}

	meta, err := s.conversationViewMeta(ctx, conv, in.UserID)
	if err != nil {
		return nil, err
	}

	var rows []model.Message
	if direction == "before" {
		rows, err = s.chat.ListMessagesByConversationBefore(ctx, conversationID, in.UserID, cursor, limit+1)
	} else {
		rows, err = s.chat.ListMessagesByConversationAfter(ctx, conversationID, in.UserID, cursor, limit+1)
	}
	if err != nil {
		return nil, err
	}

	var page *MessageHistoryResponse
	if direction == "before" {
		page = buildMessageHistoryBeforePage(rows, limit)
	} else {
		page = buildMessageHistoryPage(rows, limit)
	}
	page.Direction = direction
	if err := s.enrichHistoryItems(ctx, in.UserID, conv, page.Items); err != nil {
		return nil, err
	}
	page.CanMessage = meta.CanMessage
	page.Online = meta.Online
	page.LastSeenAt = meta.LastSeenAt
	pins := activePinnedMessages(conv.PinnedMessages, time.Now().UTC())
	if len(pins) != len(conv.PinnedMessages) {
		_ = s.chat.ReplacePinnedMessages(ctx, conversationID, pins)
	}
	page.PinnedMessages, err = s.buildPinnedMessageItems(ctx, pins)
	if err != nil {
		return nil, err
	}
	return page, nil
}

// ListMessagesAround returns a small chronological window around a target message.
// Used for WhatsApp-style search jump without loading tens of thousands of rows.
func (s *Service) ListMessagesAround(ctx context.Context, in ListMessagesAroundInput) (*MessageAroundResponse, error) {
	conversationID, err := parseObjectID(in.ConversationID, "conversation_id")
	if err != nil {
		return nil, err
	}
	messageID, err := parseObjectID(in.MessageID, "message_id")
	if err != nil {
		return nil, err
	}
	beforeLimit, err := parseLimit(in.BeforeRaw, defaultAroundBefore, maxAroundSide)
	if err != nil {
		return nil, fmt.Errorf("%w: before must be a positive integer", ErrInvalidInput)
	}
	afterLimit, err := parseLimit(in.AfterRaw, defaultAroundAfter, maxAroundSide)
	if err != nil {
		return nil, fmt.Errorf("%w: after must be a positive integer", ErrInvalidInput)
	}

	conv, err := s.chat.FindConversationByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if conv, err = s.authorizeConversationAccess(ctx, conv, in.UserID); err != nil {
		return nil, err
	}

	found, err := s.chat.FindMessagesByIDs(ctx, []bson.ObjectID{messageID})
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, ErrMessageNotFound
	}
	target := found[0]
	if target.ConversationID != conversationID {
		return nil, ErrMessageNotFound
	}
	if messageDeletedFor(target, in.UserID) {
		return nil, ErrMessageNotFound
	}

	anchor := &chatrepo.MessageCursor{CreatedAt: target.CreatedAt, ID: target.ID}
	beforeRows, err := s.chat.ListMessagesByConversationBefore(ctx, conversationID, in.UserID, anchor, beforeLimit+1)
	if err != nil {
		return nil, err
	}
	afterRows, err := s.chat.ListMessagesByConversationAfter(ctx, conversationID, in.UserID, anchor, afterLimit+1)
	if err != nil {
		return nil, err
	}

	hasMoreBefore := int64(len(beforeRows)) > beforeLimit
	if hasMoreBefore {
		beforeRows = beforeRows[len(beforeRows)-int(beforeLimit):]
	}
	hasMoreAfter := int64(len(afterRows)) > afterLimit
	if hasMoreAfter {
		afterRows = afterRows[:afterLimit]
	}

	rows := make([]model.Message, 0, len(beforeRows)+1+len(afterRows))
	rows = append(rows, beforeRows...)
	rows = append(rows, target)
	rows = append(rows, afterRows...)

	items := make([]HistoryMessageItem, 0, len(rows))
	for _, msg := range rows {
		items = append(items, toHistoryMessageItem(msg))
	}
	if err := s.enrichHistoryItems(ctx, in.UserID, conv, items); err != nil {
		return nil, err
	}

	meta, err := s.conversationViewMeta(ctx, conv, in.UserID)
	if err != nil {
		return nil, err
	}

	resp := &MessageAroundResponse{
		Items:           items,
		TargetMessageID: target.ID.Hex(),
		Before:          beforeLimit,
		After:           afterLimit,
		HasMoreBefore:   hasMoreBefore,
		HasMoreAfter:    hasMoreAfter,
		CanMessage:      meta.CanMessage,
		Online:          meta.Online,
		LastSeenAt:      meta.LastSeenAt,
	}
	if len(items) > 0 {
		first := items[0].Cursor
		last := items[len(items)-1].Cursor
		resp.BeforeCursor = &first
		resp.AfterCursor = &last
	}
	return resp, nil
}

type conversationViewMeta struct {
	CanMessage bool
	Online     bool
	LastSeenAt *time.Time
}

func (s *Service) conversationViewMeta(ctx context.Context, conv *model.Conversation, userID bson.ObjectID) (conversationViewMeta, error) {
	meta := conversationViewMeta{}
	if conv == nil {
		return meta, nil
	}
	switch conv.Type {
	case model.ConversationTypePrivate:
		if otherID, ok := otherParticipant(conv.Participants, userID); ok {
			friends, err := s.chat.AreFriends(ctx, userID, otherID)
			if err != nil {
				return meta, err
			}
			meta.CanMessage = friends
			meta.Online = s.onlineByIDs(ctx, []bson.ObjectID{otherID})[otherID.Hex()]
			if !meta.Online && s.users != nil {
				if other, err := s.users.FindByID(ctx, otherID); err != nil {
					return meta, err
				} else if other != nil {
					meta.LastSeenAt = other.LastSeenAt
				}
			}
		}
	case model.ConversationTypeSelf:
		meta.CanMessage = isParticipant(conv.Participants, userID)
	case model.ConversationTypeGroup:
		meta.CanMessage = conv.IsActive() && conv.IsActiveMember(userID)
	}
	return meta, nil
}

func (s *Service) enrichHistoryItems(ctx context.Context, viewerID bson.ObjectID, conv *model.Conversation, items []HistoryMessageItem) error {
	if len(items) == 0 {
		return nil
	}
	convType := ""
	if conv != nil {
		convType = conv.Type
	}
	if convType == model.ConversationTypeGroup {
		messageIDs := make([]bson.ObjectID, 0, len(items))
		outgoingIDs := make([]bson.ObjectID, 0, len(items))
		for _, item := range items {
			oid, err := bson.ObjectIDFromHex(item.MessageID)
			if err != nil {
				continue
			}
			messageIDs = append(messageIDs, oid)
			if item.SenderID == viewerID.Hex() {
				outgoingIDs = append(outgoingIDs, oid)
			}
		}
		receipts, err := s.chat.FindReceiptsByMessageIDsForUser(ctx, viewerID, messageIDs)
		if err != nil {
			return err
		}
		aggregates, err := s.chat.AggregateOutgoingGroupStatuses(ctx, outgoingIDs)
		if err != nil {
			return err
		}
		for i := range items {
			if items[i].SenderID == viewerID.Hex() {
				if status, ok := aggregates[items[i].MessageID]; ok && status != "" {
					items[i].Status = status
				} else {
					items[i].Status = model.MessageStatusSent
				}
				continue
			}
			if receipt, ok := receipts[items[i].MessageID]; ok {
				items[i].Status = receipt.Status
			}
		}
	}
	if err := s.attachHistorySenders(ctx, items); err != nil {
		return err
	}
	if err := s.attachHistoryMediaMeta(ctx, items); err != nil {
		return err
	}
	if convType == model.ConversationTypeGroup {
		applyGroupNicknamesToSenders(items, conv)
	} else if convType == model.ConversationTypePrivate {
		if err := s.applyContactNicknamesToSenders(ctx, viewerID, items); err != nil {
			return err
		}
	}
	if err := s.applyHistorySharedContactFriendFlags(ctx, viewerID, items); err != nil {
		return err
	}
	if err := s.attachHistoryStars(ctx, viewerID, items); err != nil {
		return err
	}
	return s.attachHistoryReplies(ctx, viewerID, items)
}

func (s *Service) attachHistoryStars(ctx context.Context, viewerID bson.ObjectID, items []HistoryMessageItem) error {
	if s == nil || s.chat == nil || len(items) == 0 {
		return nil
	}
	ids := make([]bson.ObjectID, 0, len(items))
	for _, item := range items {
		oid, err := bson.ObjectIDFromHex(item.MessageID)
		if err != nil {
			continue
		}
		ids = append(ids, oid)
	}
	starred, err := s.chat.ListStarredMessageIDsAmong(ctx, viewerID, ids)
	if err != nil {
		return err
	}
	if len(starred) == 0 {
		return nil
	}
	for i := range items {
		if starred[items[i].MessageID] {
			items[i].Starred = true
		}
	}
	return nil
}

func (s *Service) attachHistoryMediaMeta(ctx context.Context, items []HistoryMessageItem) error {
	if s == nil || s.media == nil || len(items) == 0 {
		return nil
	}
	for i := range items {
		if items[i].Deleted || items[i].MediaID == nil {
			continue
		}
		oid, err := bson.ObjectIDFromHex(*items[i].MediaID)
		if err != nil {
			continue
		}
		media, err := s.media.FindByID(ctx, oid)
		if err != nil {
			return err
		}
		if media == nil {
			continue
		}
		if media.OriginalFilename != "" {
			items[i].Filename = optionalString(media.OriginalFilename)
		}
		if media.MIMEType != "" {
			items[i].MIMEType = optionalString(media.MIMEType)
		}
		if media.FileSize > 0 {
			size := media.FileSize
			items[i].FileSize = &size
		}
	}
	return nil
}

func (s *Service) applyContactNicknamesToSenders(ctx context.Context, viewerID bson.ObjectID, items []HistoryMessageItem) error {
	if s == nil || s.nicknames == nil || len(items) == 0 {
		return nil
	}
	ids := make([]bson.ObjectID, 0, len(items))
	seen := map[string]struct{}{}
	for _, item := range items {
		if item.SenderID == "" || item.SenderID == viewerID.Hex() {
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
	if len(ids) == 0 {
		return nil
	}
	nicks, err := s.nicknames.NicknamesAmong(ctx, viewerID, ids)
	if err != nil {
		return err
	}
	if len(nicks) == 0 {
		return nil
	}
	for i := range items {
		nick := nicks[items[i].SenderID]
		if nick == "" || items[i].Sender == nil {
			continue
		}
		items[i].Sender.DisplayName = optionalString(nick)
	}
	return nil
}

func normalizeHistoryDirection(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "after":
		return "after", nil
	case "before":
		return "before", nil
	case "latest":
		return "latest", nil
	default:
		return "", fmt.Errorf("%w: direction must be after, before, or latest", ErrInvalidInput)
	}
}

// MessageSearchResponse is a paginated in-conversation search page (text and/or date).
type MessageSearchResponse struct {
	Items      []HistoryMessageItem `json:"items"`
	Limit      int64                `json:"limit"`
	NextCursor *string              `json:"next_cursor"`
	HasMore    bool                 `json:"has_more"`
	Query      string               `json:"query"`
	Date       *string              `json:"date,omitempty"`
	DateFrom   *string              `json:"date_from,omitempty"`
	DateTo     *string              `json:"date_to,omitempty"`
}

// SearchMessagesInput is the authenticated in-conversation message search query.
type SearchMessagesInput struct {
	UserID         bson.ObjectID
	ConversationID string
	QueryRaw       string
	LimitRaw       string
	CursorRaw      string
	// DateRaw is YYYY-MM-DD for a single calendar day (WhatsApp "search by date").
	DateRaw string
	// DateFromRaw / DateToRaw are inclusive YYYY-MM-DD bounds (optional range).
	DateFromRaw string
	DateToRaw   string
	// TzOffsetMinutesRaw shifts calendar-day bounds into the client's local timezone.
	// Example: Pakistan UTC+5 → "300". Default 0 (UTC).
	TzOffsetMinutesRaw string
}

// SearchMessages finds messages by text and/or date in a conversation.
// Text: substring match on text messages. Date-only: all visible types that day/range.
// Results are newest-first. Cursor pages to older matches.
func (s *Service) SearchMessages(ctx context.Context, in SearchMessagesInput) (*MessageSearchResponse, error) {
	conversationID, err := parseObjectID(in.ConversationID, "conversation_id")
	if err != nil {
		return nil, err
	}

	query, err := normalizeSearchQueryOptional(in.QueryRaw)
	if err != nil {
		return nil, err
	}
	from, toExclusive, dateMeta, err := parseSearchDateWindow(in)
	if err != nil {
		return nil, err
	}
	if query == "" && from == nil && toExclusive == nil {
		return nil, fmt.Errorf("%w: provide q and/or date (or date_from / date_to)", ErrInvalidInput)
	}

	limit, err := parseLimit(in.LimitRaw, defaultSearchLimit, maxSearchLimit)
	if err != nil {
		return nil, err
	}

	before, err := decodeMessageCursor(in.CursorRaw)
	if err != nil {
		return nil, err
	}

	conv, err := s.chat.FindConversationByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if _, err = s.authorizeConversationAccess(ctx, conv, in.UserID); err != nil {
		return nil, err
	}

	rows, err := s.chat.SearchMessagesInConversation(ctx, conversationID, in.UserID, chatrepo.MessageSearchFilter{
		Query:       query,
		From:        from,
		ToExclusive: toExclusive,
		Before:      before,
		Limit:       limit + 1,
	})
	if err != nil {
		return nil, err
	}

	page := buildMessageSearchPage(rows, limit, query, dateMeta)
	if err := s.attachHistorySenders(ctx, page.Items); err != nil {
		return nil, err
	}
	if err := s.attachHistoryReplies(ctx, in.UserID, page.Items); err != nil {
		return nil, err
	}
	return page, nil
}

func normalizeSearchQuery(raw string) (string, error) {
	q, err := normalizeSearchQueryOptional(raw)
	if err != nil {
		return "", err
	}
	if q == "" {
		return "", fmt.Errorf("%w: q is required", ErrInvalidInput)
	}
	return q, nil
}

func normalizeSearchQueryOptional(raw string) (string, error) {
	q := strings.TrimSpace(raw)
	if q == "" {
		return "", nil
	}
	// Collapse internal whitespace so "hello   world" matches "hello world".
	q = strings.Join(strings.FieldsFunc(q, unicode.IsSpace), " ")
	if utf8.RuneCountInString(q) < minSearchQueryLength {
		return "", fmt.Errorf("%w: q is required", ErrInvalidInput)
	}
	if utf8.RuneCountInString(q) > maxSearchQueryLength {
		return "", fmt.Errorf("%w: q must be at most %d characters", ErrInvalidInput, maxSearchQueryLength)
	}
	return q, nil
}

type searchDateMeta struct {
	Date     *string
	DateFrom *string
	DateTo   *string
}

func parseSearchDateWindow(in SearchMessagesInput) (from, toExclusive *time.Time, meta searchDateMeta, err error) {
	tzOffset, err := parseTzOffsetMinutes(in.TzOffsetMinutesRaw)
	if err != nil {
		return nil, nil, meta, err
	}
	loc := time.FixedZone("client", tzOffset*60)

	date := strings.TrimSpace(in.DateRaw)
	dateFrom := strings.TrimSpace(in.DateFromRaw)
	dateTo := strings.TrimSpace(in.DateToRaw)

	if date != "" {
		start, err := parseCalendarDate(date, loc)
		if err != nil {
			return nil, nil, meta, fmt.Errorf("%w: date must be YYYY-MM-DD", ErrInvalidInput)
		}
		end := start.Add(24 * time.Hour)
		meta.Date = optionalString(date)
		return &start, &end, meta, nil
	}

	if dateFrom == "" && dateTo == "" {
		return nil, nil, meta, nil
	}

	if dateFrom != "" {
		start, err := parseCalendarDate(dateFrom, loc)
		if err != nil {
			return nil, nil, meta, fmt.Errorf("%w: date_from must be YYYY-MM-DD", ErrInvalidInput)
		}
		from = &start
		meta.DateFrom = optionalString(dateFrom)
	}
	if dateTo != "" {
		day, err := parseCalendarDate(dateTo, loc)
		if err != nil {
			return nil, nil, meta, fmt.Errorf("%w: date_to must be YYYY-MM-DD", ErrInvalidInput)
		}
		end := day.Add(24 * time.Hour)
		toExclusive = &end
		meta.DateTo = optionalString(dateTo)
	}
	if from != nil && toExclusive != nil && !from.Before(*toExclusive) {
		return nil, nil, meta, fmt.Errorf("%w: date_from must be on or before date_to", ErrInvalidInput)
	}
	return from, toExclusive, meta, nil
}

func parseCalendarDate(raw string, loc *time.Location) (time.Time, error) {
	if loc == nil {
		loc = time.UTC
	}
	return time.ParseInLocation("2006-01-02", raw, loc)
}

func parseTzOffsetMinutes(raw string) (int, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%w: tz_offset_minutes must be an integer", ErrInvalidInput)
	}
	// Allow ±14 hours in minutes.
	if n < -14*60 || n > 14*60 {
		return 0, fmt.Errorf("%w: tz_offset_minutes out of range", ErrInvalidInput)
	}
	return n, nil
}

func buildMessageSearchPage(rows []model.Message, limit int64, query string, meta searchDateMeta) *MessageSearchResponse {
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

	return &MessageSearchResponse{
		Items:      items,
		Limit:      limit,
		NextCursor: nextCursor,
		HasMore:    hasMore,
		Date:       meta.Date,
		DateFrom:   meta.DateFrom,
		DateTo:     meta.DateTo,
		Query:      query,
	}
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

func (s *Service) messageResponseWithSender(ctx context.Context, msg *model.Message, conv *model.Conversation) (*MessageResponse, error) {
	resp := toMessageResponse(msg)
	if msg == nil {
		return resp, nil
	}
	if s != nil && s.users != nil {
		user, err := s.users.FindByID(ctx, msg.SenderID)
		if err != nil {
			return nil, err
		}
		resp.Sender = toMessageSender(msg.SenderID, user)
	} else {
		resp.Sender = toMessageSender(msg.SenderID, nil)
	}
	if conv != nil && conv.Type == model.ConversationTypeGroup && resp.Sender != nil {
		if nick := groupNicknameByUser(conv)[msg.SenderID.Hex()]; nick != "" {
			resp.Sender.DisplayName = optionalString(nick)
		}
	}
	if err := s.attachMessageMediaMeta(ctx, resp); err != nil {
		return nil, err
	}
	if err := s.attachMessageReplyPreview(ctx, msg.SenderID, resp); err != nil {
		return nil, err
	}
	if err := s.applySharedContactFriendFlag(ctx, msg.SenderID, resp.SharedContact); err != nil {
		return nil, err
	}
	return resp, nil
}

func (s *Service) attachMessageMediaMeta(ctx context.Context, resp *MessageResponse) error {
	if s == nil || s.media == nil || resp == nil || resp.Deleted || resp.MediaID == nil {
		return nil
	}
	oid, err := bson.ObjectIDFromHex(*resp.MediaID)
	if err != nil {
		return nil
	}
	media, err := s.media.FindByID(ctx, oid)
	if err != nil || media == nil {
		return err
	}
	if media.OriginalFilename != "" {
		resp.Filename = optionalString(media.OriginalFilename)
	}
	if media.MIMEType != "" {
		resp.MIMEType = optionalString(media.MIMEType)
	}
	if media.FileSize > 0 {
		size := media.FileSize
		resp.FileSize = &size
	}
	return nil
}

// resolveReplyToMessageID validates an optional reply target in the same conversation.
// The target must still be visible to the sender (not delete-for-me hidden).
func (s *Service) resolveReplyToMessageID(
	ctx context.Context,
	conversationID, senderID bson.ObjectID,
	replyToRaw string,
) (*bson.ObjectID, error) {
	raw := strings.TrimSpace(replyToRaw)
	if raw == "" {
		return nil, nil
	}
	replyID, err := parseObjectID(raw, "reply_to_message_id")
	if err != nil {
		return nil, err
	}
	messages, err := s.chat.FindMessagesByIDs(ctx, []bson.ObjectID{replyID})
	if err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, ErrMessageNotFound
	}
	target := messages[0]
	if target.ConversationID != conversationID {
		return nil, fmt.Errorf("%w: reply_to_message_id must be in this conversation", ErrInvalidInput)
	}
	if messageDeletedFor(target, senderID) {
		return nil, ErrMessageNotFound
	}
	// Replies to delete-for-everyone tombstones are allowed (quote shows as deleted).
	return &replyID, nil
}

func messageDeletedFor(msg model.Message, userID bson.ObjectID) bool {
	for _, id := range msg.DeletedFor {
		if id == userID {
			return true
		}
	}
	return false
}

func (s *Service) attachMessageReplyPreview(ctx context.Context, viewerID bson.ObjectID, resp *MessageResponse) error {
	if s == nil || resp == nil || resp.ReplyToMessageID == nil || *resp.ReplyToMessageID == "" {
		return nil
	}
	preview, err := s.buildReplyPreview(ctx, viewerID, *resp.ReplyToMessageID)
	if err != nil {
		return err
	}
	resp.ReplyTo = preview
	return nil
}

// attachLastMessageReplies fills reply_to previews on conversation list last_message rows.
func (s *Service) attachLastMessageReplies(ctx context.Context, items []ConversationListItem) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]bson.ObjectID, 0)
	seen := map[string]struct{}{}
	for _, item := range items {
		last := item.LastMessage
		if last == nil || last.ReplyToMessageID == nil || *last.ReplyToMessageID == "" {
			continue
		}
		if _, ok := seen[*last.ReplyToMessageID]; ok {
			continue
		}
		oid, err := bson.ObjectIDFromHex(*last.ReplyToMessageID)
		if err != nil {
			continue
		}
		seen[*last.ReplyToMessageID] = struct{}{}
		ids = append(ids, oid)
	}
	if len(ids) == 0 {
		return nil
	}
	messages, err := s.chat.FindMessagesByIDs(ctx, ids)
	if err != nil {
		return err
	}
	byID := make(map[string]model.Message, len(messages))
	senderIDs := make([]bson.ObjectID, 0, len(messages))
	senderSeen := map[string]struct{}{}
	for _, msg := range messages {
		byID[msg.ID.Hex()] = msg
		if _, ok := senderSeen[msg.SenderID.Hex()]; ok {
			continue
		}
		senderSeen[msg.SenderID.Hex()] = struct{}{}
		senderIDs = append(senderIDs, msg.SenderID)
	}
	users, err := s.usersByID(ctx, senderIDs)
	if err != nil {
		return err
	}
	for i := range items {
		last := items[i].LastMessage
		if last == nil || last.ReplyToMessageID == nil {
			continue
		}
		msg, ok := byID[*last.ReplyToMessageID]
		if !ok {
			last.ReplyTo = &MessageReplyPreview{
				MessageID: *last.ReplyToMessageID,
				Deleted:   true,
			}
			continue
		}
		last.ReplyTo = replyPreviewFromMessage(msg, users[msg.SenderID.Hex()])
	}
	return nil
}

func (s *Service) attachHistoryReplies(ctx context.Context, viewerID bson.ObjectID, items []HistoryMessageItem) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]bson.ObjectID, 0)
	seen := map[string]struct{}{}
	for _, item := range items {
		if item.ReplyToMessageID == nil || *item.ReplyToMessageID == "" {
			continue
		}
		if _, ok := seen[*item.ReplyToMessageID]; ok {
			continue
		}
		oid, err := bson.ObjectIDFromHex(*item.ReplyToMessageID)
		if err != nil {
			continue
		}
		seen[*item.ReplyToMessageID] = struct{}{}
		ids = append(ids, oid)
	}
	if len(ids) == 0 {
		return nil
	}
	messages, err := s.chat.FindMessagesByIDs(ctx, ids)
	if err != nil {
		return err
	}
	byID := make(map[string]model.Message, len(messages))
	senderIDs := make([]bson.ObjectID, 0, len(messages))
	senderSeen := map[string]struct{}{}
	for _, msg := range messages {
		byID[msg.ID.Hex()] = msg
		if _, ok := senderSeen[msg.SenderID.Hex()]; ok {
			continue
		}
		senderSeen[msg.SenderID.Hex()] = struct{}{}
		senderIDs = append(senderIDs, msg.SenderID)
	}
	users, err := s.usersByID(ctx, senderIDs)
	if err != nil {
		return err
	}
	for i := range items {
		if items[i].ReplyToMessageID == nil {
			continue
		}
		msg, ok := byID[*items[i].ReplyToMessageID]
		if !ok || messageDeletedFor(msg, viewerID) {
			items[i].ReplyTo = &MessageReplyPreview{
				MessageID: *items[i].ReplyToMessageID,
				Deleted:   true,
			}
			continue
		}
		items[i].ReplyTo = replyPreviewFromMessage(msg, users[msg.SenderID.Hex()])
	}
	return nil
}

func (s *Service) buildReplyPreview(ctx context.Context, viewerID bson.ObjectID, replyToID string) (*MessageReplyPreview, error) {
	_ = viewerID
	oid, err := bson.ObjectIDFromHex(replyToID)
	if err != nil {
		return &MessageReplyPreview{MessageID: replyToID, Deleted: true}, nil
	}
	messages, err := s.chat.FindMessagesByIDs(ctx, []bson.ObjectID{oid})
	if err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return &MessageReplyPreview{MessageID: replyToID, Deleted: true}, nil
	}
	msg := messages[0]
	if messageDeletedForEveryone(msg) || messageDeletedFor(msg, viewerID) {
		return &MessageReplyPreview{
			MessageID:   replyToID,
			SenderID:    msg.SenderID.Hex(),
			MessageType: msg.MessageType,
			Deleted:     true,
		}, nil
	}
	var user *authmodel.User
	if s.users != nil {
		user, err = s.users.FindByID(ctx, msg.SenderID)
		if err != nil {
			return nil, err
		}
	}
	return replyPreviewFromMessage(msg, user), nil
}

func replyPreviewFromMessage(msg model.Message, user *authmodel.User) *MessageReplyPreview {
	if messageDeletedForEveryone(msg) {
		return &MessageReplyPreview{
			MessageID:   msg.ID.Hex(),
			SenderID:    msg.SenderID.Hex(),
			Sender:      toMessageSender(msg.SenderID, user),
			MessageType: msg.MessageType,
			Deleted:     true,
		}
	}
	content := msg.Content
	if msg.MessageType == model.MessageTypeContact && content == "" {
		content = contactPreviewLabel(msg.SharedContact)
	}
	preview := &MessageReplyPreview{
		MessageID:   msg.ID.Hex(),
		SenderID:    msg.SenderID.Hex(),
		Sender:      toMessageSender(msg.SenderID, user),
		MessageType: msg.MessageType,
		Content:     truncateReplyContent(content),
		MediaID:     mediaIDString(msg.MediaID),
	}
	if preview.MediaID != nil {
		preview.URL = mediaURLString(*preview.MediaID)
	}
	return preview
}

func contactPreviewLabel(c *model.SharedContact) string {
	if c == nil {
		return "Contact"
	}
	if c.DisplayName != nil && strings.TrimSpace(*c.DisplayName) != "" {
		return "Contact: " + strings.TrimSpace(*c.DisplayName)
	}
	if c.Username != nil && strings.TrimSpace(*c.Username) != "" {
		return "Contact: @" + strings.TrimSpace(*c.Username)
	}
	return "Contact"
}

func truncateReplyContent(content string) string {
	const maxRunes = 200
	runes := []rune(strings.TrimSpace(content))
	if len(runes) <= maxRunes {
		return string(runes)
	}
	return string(runes[:maxRunes]) + "…"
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

// buildMessageHistoryBeforePage trims the oldest overflow row and points next_cursor
// at the oldest remaining message (for the next older page).
func buildMessageHistoryBeforePage(rows []model.Message, limit int64) *MessageHistoryResponse {
	hasMore := int64(len(rows)) > limit
	if hasMore {
		rows = rows[len(rows)-int(limit):]
	}

	items := make([]HistoryMessageItem, 0, len(rows))
	for _, msg := range rows {
		items = append(items, toHistoryMessageItem(msg))
	}

	var nextCursor *string
	if hasMore && len(rows) > 0 {
		first := rows[0]
		encoded := encodeMessageCursor(first.CreatedAt, first.ID)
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
	status := msg.Status
	if status == "" {
		status = model.MessageStatusSent
	}
	item := HistoryMessageItem{
		MessageID:        msg.ID.Hex(),
		ConversationID:   msg.ConversationID.Hex(),
		SenderID:         msg.SenderID.Hex(),
		MessageType:      msg.MessageType,
		Content:          msg.Content,
		MediaID:          mediaIDString(msg.MediaID),
		DurationSeconds:  cloneIntPtr(msg.DurationSeconds),
		ReplyToMessageID: mediaIDString(msg.ReplyToMessageID),
		SharedContact:    toSharedContactView(msg.SharedContact),
		Status:           status,
		DeliveredAt:      msg.DeliveredAt,
		ReadAt:           msg.ReadAt,
		CreatedAt:        msg.CreatedAt,
		Cursor:           encodeMessageCursor(msg.CreatedAt, msg.ID),
	}
	if !msg.ReceiverID.IsZero() {
		item.ReceiverID = msg.ReceiverID.Hex()
	}
	if messageDeletedForEveryone(msg) {
		item.Deleted = true
		item.Content = ""
		item.MediaID = nil
		item.URL = nil
		item.DurationSeconds = nil
		item.ReplyToMessageID = nil
		item.ReplyTo = nil
		item.SharedContact = nil
		return item
	}
	if msg.EditedAt != nil {
		item.Edited = true
		item.EditedAt = msg.EditedAt
	}
	if msg.Forwarded || msg.ForwardCount > 0 {
		item.Forwarded = true
		item.ForwardedManyTimes = forwardedManyTimes(msg.ForwardCount)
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
		ID:               msg.ID.Hex(),
		ConversationID:   msg.ConversationID.Hex(),
		SenderID:         msg.SenderID.Hex(),
		MessageType:      msg.MessageType,
		Content:          msg.Content,
		MediaID:          mediaIDString(msg.MediaID),
		DurationSeconds:  cloneIntPtr(msg.DurationSeconds),
		ReplyToMessageID: mediaIDString(msg.ReplyToMessageID),
		SharedContact:    toSharedContactView(msg.SharedContact),
		Status:           msg.Status,
		CreatedAt:        msg.CreatedAt,
		UpdatedAt:        msg.UpdatedAt,
	}
	if !msg.ReceiverID.IsZero() {
		resp.ReceiverID = msg.ReceiverID.Hex()
	}
	if messageDeletedForEveryone(*msg) {
		resp.Deleted = true
		resp.Content = ""
		resp.MediaID = nil
		resp.URL = nil
		resp.DurationSeconds = nil
		resp.ReplyToMessageID = nil
		resp.ReplyTo = nil
		resp.SharedContact = nil
		return resp
	}
	if msg.EditedAt != nil {
		resp.Edited = true
		resp.EditedAt = msg.EditedAt
	}
	if msg.Forwarded || msg.ForwardCount > 0 {
		resp.Forwarded = true
		resp.ForwardedManyTimes = forwardedManyTimes(msg.ForwardCount)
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
