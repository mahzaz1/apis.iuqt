package websocket

import (
	"encoding/json"
	"fmt"
)

// Event type values for the local WebSocket chat protocol.
const (
	EventConnectionReady     = "connection.ready"
	EventMessageSend         = "message.send"
	EventMessageSendImage    = "message.send_image"
	EventMessageSendVideo    = "message.send_video"
	EventMessageSendAudio    = "message.send_audio"
	EventMessageSendDocument = "message.send_document"
	EventMessageSent         = "message.sent"
	EventMessageNew          = "message.new"
	EventMessageDelivered    = "message.delivered"
	// EventMessageAckDelivered is client → server: device confirms it received messages
	// (after history sync / cold start). Server replies with message.delivered to senders.
	EventMessageAckDelivered = "message.ack_delivered"
	EventMessageRead         = "message.read"
	// EventMessageDeleted: delete-for-me goes only to the deleting user.
	// Delete-for-everyone (data.for_everyone=true) is pushed to all participants.
	EventMessageDeleted = "message.deleted"
	// EventMessageEdited is pushed to all conversation participants when a sender edits text.
	EventMessageEdited = "message.edited"
	// EventConversationDeleted is pushed only to the user who hid/deleted a chat for themselves.
	EventConversationDeleted = "conversation.deleted"
	EventPresenceUpdate      = "presence.update"
	// EventClientVisibility is client → server: app foreground/background + open chat.
	// Used so minimized / other-screen users still get tray push while viewing a chat suppresses it.
	EventClientVisibility = "client.visibility"
	// EventNotificationClear is server → client: dismiss tray notifications for one conversation.
	// The API cannot clear OS notifications directly; Flutter must cancel local notifications.
	EventNotificationClear = "notification.clear"
	EventGroupUpdated       = "group.updated"
	EventGroupMemberAdded   = "group.member_added"
	EventGroupMemberRemoved = "group.member_removed"
	EventGroupMemberLeft    = "group.member_left"

	// EventUserProfileUpdated pushes public profile fields (name, username, photo)
	// to friends and people who share a chat. Private fields are never included.
	EventUserProfileUpdated     = "user.profile_updated"
	EventFriendRequestReceived  = "friend.request_received"
	EventFriendRequestAccepted  = "friend.request_accepted"
	EventFriendRequestRejected  = "friend.request_rejected"
	EventFriendRequestCancelled = "friend.request_cancelled"
	EventFriendRemoved          = "friend.removed"
	EventFriendBlocked          = "friend.blocked"
	EventFriendUnblocked        = "friend.unblocked"
	// EventContactNicknameUpdated is private to the owner (only they see the nickname).
	EventContactNicknameUpdated = "contact.nickname_updated"

	// EventSessionReplaced is pushed to older device sockets when the same account
	// logs in elsewhere. data.session_id is the winning (new) session.
	EventSessionReplaced = "session.replaced"

	// EventMessagePinned / EventMessageUnpinned are conversation-wide (all participants).
	EventMessagePinned   = "message.pinned"
	EventMessageUnpinned = "message.unpinned"

	// EventMessageStarred / EventMessageUnstarred are private to the starring user
	// (multi-device sync only — peers never receive these).
	EventMessageStarred   = "message.starred"
	EventMessageUnstarred = "message.unstarred"

	EventCallIncoming                = "call.incoming"
	EventCallRinging                 = "call.ringing"
	EventCallAccepted                = "call.accepted"
	EventCallDeclined                = "call.declined"
	EventCallCancelled               = "call.cancelled"
	EventCallBusy                    = "call.busy"
	EventCallMissed                  = "call.missed"
	EventCallStarted                 = "call.started"
	EventCallEnded                   = "call.ended"
	EventCallParticipantInvited      = "call.participant_invited"
	EventCallParticipantJoined       = "call.participant_joined"
	EventCallParticipantDeclined     = "call.participant_declined"
	EventCallParticipantLeft         = "call.participant_left"
	EventCallParticipantDisconnected = "call.participant_disconnected"
	EventCallParticipantReconnected  = "call.participant_reconnected"
	EventCallMuteChanged             = "call.mute_changed"
	EventCallCameraChanged           = "call.camera_changed"
	EventCallMediaModeChanged        = "call.media_mode_changed"
	EventCallUpdated                 = "call.updated"

	EventError = "error"
)

// PresenceUpdateData is pushed to friends when a user goes online/offline.
type PresenceUpdateData struct {
	UserID     string  `json:"user_id"`
	Online     bool    `json:"online"`
	LastSeenAt *string `json:"last_seen_at"` // RFC3339; null while online
}

// ConnectionReadyData is sent once after a successful WebSocket upgrade/register.
type ConnectionReadyData struct {
	ConnectionID string   `json:"connection_id"`
	UserID       string   `json:"user_id"`
	ServerTime   string   `json:"server_time"`
	Sync         SyncHint `json:"sync"`
}

// SyncHint tells clients how to catch up after reconnect without a second history API.
type SyncHint struct {
	// HistoryPath is the HTTP API used to fetch missed messages per conversation.
	HistoryPath string `json:"history_path"`
	// ConversationsPath lists conversations the client should sync.
	ConversationsPath string `json:"conversations_path"`
	// DeliveredPath acknowledges receipt after sync (double grey ticks for the sender).
	DeliveredPath string `json:"delivered_path"`
	// ReadPath marks messages read when the user opens the conversation.
	ReadPath string `json:"read_path"`
	// UseCursor tells clients to pass their last processed message cursor as ?cursor=.
	UseCursor bool `json:"use_cursor"`
	// DedupeBy explains how to merge history pages with live message.new events.
	DedupeBy string `json:"dedupe_by"`
}

// Envelope is the top-level WebSocket JSON event.
type Envelope struct {
	Type  string          `json:"type"`
	Data  json.RawMessage `json:"data,omitempty"`
	Error *ErrorPayload   `json:"error,omitempty"`
}

// MessageSendData is the client payload for message.send.
type MessageSendData struct {
	ConversationID   string `json:"conversation_id"`
	Content          string `json:"content"`
	ReplyToMessageID string `json:"reply_to_message_id,omitempty"`
}

// MessageSendImageData is the client payload for message.send_image.
type MessageSendImageData struct {
	ConversationID   string `json:"conversation_id"`
	MediaID          string `json:"media_id"`
	ReplyToMessageID string `json:"reply_to_message_id,omitempty"`
}

// MessageSendVideoData is the client payload for message.send_video.
type MessageSendVideoData struct {
	ConversationID   string `json:"conversation_id"`
	MediaID          string `json:"media_id"`
	ReplyToMessageID string `json:"reply_to_message_id,omitempty"`
}

// MessageSendAudioData is the client payload for message.send_audio.
type MessageSendAudioData struct {
	ConversationID   string `json:"conversation_id"`
	MediaID          string `json:"media_id"`
	DurationSeconds  *int   `json:"duration_seconds,omitempty"`
	ReplyToMessageID string `json:"reply_to_message_id,omitempty"`
}

// MessageSendDocumentData is the client payload for message.send_document.
type MessageSendDocumentData struct {
	ConversationID   string `json:"conversation_id"`
	MediaID          string `json:"media_id"`
	ReplyToMessageID string `json:"reply_to_message_id,omitempty"`
}

// MessageReadData is the client payload for message.read.
type MessageReadData struct {
	ConversationID string   `json:"conversation_id"`
	MessageIDs     []string `json:"message_ids"`
}

// MessageAckDeliveredData is the client payload for message.ack_delivered.
type MessageAckDeliveredData struct {
	ConversationID string   `json:"conversation_id"`
	MessageIDs     []string `json:"message_ids"`
}

// ClientVisibilityData is the client payload for client.visibility.
type ClientVisibilityData struct {
	// AppState is "foreground" or "background". Empty keeps previous / default foreground.
	AppState string `json:"app_state,omitempty"`
	// ConversationID is the chat currently open; empty clears active chat.
	ConversationID string `json:"conversation_id,omitempty"`
	// ClearConversation when true clears active conversation even if ConversationID is empty.
	ClearConversation bool `json:"clear_conversation,omitempty"`
}

// ErrorPayload describes a WebSocket protocol or business error.
type ErrorPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// EncodeEnvelope marshals an event envelope to JSON bytes.
func EncodeEnvelope(env Envelope) ([]byte, error) {
	data, err := json.Marshal(env)
	if err != nil {
		return nil, fmt.Errorf("encode envelope: %w", err)
	}
	return data, nil
}

// DecodeEnvelope parses a client event envelope.
func DecodeEnvelope(raw []byte) (*Envelope, error) {
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("invalid JSON event")
	}
	if env.Type == "" {
		return nil, fmt.Errorf("event type is required")
	}
	return &env, nil
}

// DecodeMessageSendData parses message.send data.
func DecodeMessageSendData(raw json.RawMessage) (*MessageSendData, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("event data is required")
	}
	var data MessageSendData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("invalid message.send data")
	}
	if data.ConversationID == "" {
		return nil, fmt.Errorf("conversation_id is required")
	}
	return &data, nil
}

// DecodeMessageSendImageData parses message.send_image data.
func DecodeMessageSendImageData(raw json.RawMessage) (*MessageSendImageData, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("event data is required")
	}
	var data MessageSendImageData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("invalid message.send_image data")
	}
	if data.ConversationID == "" {
		return nil, fmt.Errorf("conversation_id is required")
	}
	if data.MediaID == "" {
		return nil, fmt.Errorf("media_id is required")
	}
	return &data, nil
}

// DecodeMessageSendVideoData parses message.send_video data.
func DecodeMessageSendVideoData(raw json.RawMessage) (*MessageSendVideoData, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("event data is required")
	}
	var data MessageSendVideoData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("invalid message.send_video data")
	}
	if data.ConversationID == "" {
		return nil, fmt.Errorf("conversation_id is required")
	}
	if data.MediaID == "" {
		return nil, fmt.Errorf("media_id is required")
	}
	return &data, nil
}

// DecodeMessageSendAudioData parses message.send_audio data.
func DecodeMessageSendAudioData(raw json.RawMessage) (*MessageSendAudioData, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("event data is required")
	}
	var data MessageSendAudioData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("invalid message.send_audio data")
	}
	if data.ConversationID == "" {
		return nil, fmt.Errorf("conversation_id is required")
	}
	if data.MediaID == "" {
		return nil, fmt.Errorf("media_id is required")
	}
	return &data, nil
}

// DecodeMessageSendDocumentData parses message.send_document data.
func DecodeMessageSendDocumentData(raw json.RawMessage) (*MessageSendDocumentData, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("event data is required")
	}
	var data MessageSendDocumentData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("invalid message.send_document data")
	}
	if data.ConversationID == "" {
		return nil, fmt.Errorf("conversation_id is required")
	}
	if data.MediaID == "" {
		return nil, fmt.Errorf("media_id is required")
	}
	return &data, nil
}

// DecodeMessageReadData parses message.read data.
func DecodeMessageReadData(raw json.RawMessage) (*MessageReadData, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("event data is required")
	}
	var data MessageReadData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("invalid message.read data")
	}
	if data.ConversationID == "" {
		return nil, fmt.Errorf("conversation_id is required")
	}
	if len(data.MessageIDs) == 0 {
		return nil, fmt.Errorf("message_ids is required")
	}
	return &data, nil
}

// DecodeMessageAckDeliveredData parses message.ack_delivered data.
func DecodeMessageAckDeliveredData(raw json.RawMessage) (*MessageAckDeliveredData, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("event data is required")
	}
	var data MessageAckDeliveredData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("invalid message.ack_delivered data")
	}
	if data.ConversationID == "" {
		return nil, fmt.Errorf("conversation_id is required")
	}
	if len(data.MessageIDs) == 0 {
		return nil, fmt.Errorf("message_ids is required")
	}
	return &data, nil
}

// DecodeClientVisibilityData parses client.visibility data.
func DecodeClientVisibilityData(raw json.RawMessage) (*ClientVisibilityData, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("event data is required")
	}
	var data ClientVisibilityData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("invalid client.visibility data")
	}
	return &data, nil
}

// NewErrorEnvelope builds an error event for the client.
func NewErrorEnvelope(code, message string) Envelope {
	return Envelope{
		Type: EventError,
		Error: &ErrorPayload{
			Code:    code,
			Message: message,
		},
	}
}

// NewDataEnvelope builds a typed event with a JSON data payload.
func NewDataEnvelope(eventType string, data any) (Envelope, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return Envelope{}, fmt.Errorf("encode event data: %w", err)
	}
	return Envelope{
		Type: eventType,
		Data: raw,
	}, nil
}
