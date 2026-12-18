package notify

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const maxPreviewRunes = 120

// payloadToData flattens PushPayload into string extras for push providers.
func payloadToData(p PushPayload) map[string]string {
	data := map[string]string{"type": p.Type}
	put := func(key, val string) {
		if strings.TrimSpace(val) != "" {
			data[key] = val
		}
	}
	put("call_id", p.CallID)
	put("media_mode", p.MediaMode)
	put("call_type", p.CallType)
	put("caller_id", p.CallerID)
	put("caller_name", p.CallerName)
	put("conversation_id", p.ConversationID)
	put("ringing_expires_at", p.RingingExpiresAt)
	put("message_id", p.MessageID)
	put("message_type", p.MessageType)
	put("preview", p.Preview)
	put("sender_id", p.SenderID)
	put("sender_name", p.SenderName)
	put("request_id", p.RequestID)
	put("user_id", p.UserID)
	put("user_name", p.UserName)
	put("group_name", p.GroupName)
	if p.UnreadCount > 0 {
		put("unread_count", FormatUnread(p.UnreadCount))
	}
	return data
}

// AlertTitleBody returns the notification title and alert body for a payload.
func AlertTitleBody(p PushPayload) (title, alert string) {
	switch p.Type {
	case TypeIncomingCall:
		title = "Incoming call"
		if name := strings.TrimSpace(p.CallerName); name != "" {
			alert = name
		} else {
			alert = "Incoming call"
		}
	case TypeCallCancelled:
		title = "Call"
		alert = "Call cancelled"
	case TypeCallEnded:
		title = "Call"
		alert = "Call ended"
	case TypeCallMissed:
		title = "Missed call"
		alert = "Missed call"
	case TypeNewMessage:
		title = strings.TrimSpace(p.SenderName)
		if title == "" {
			title = "New message"
		}
		if group := strings.TrimSpace(p.GroupName); group != "" {
			title = group
			sender := strings.TrimSpace(p.SenderName)
			preview := strings.TrimSpace(p.Preview)
			if sender != "" && preview != "" {
				alert = sender + ": " + preview
			} else if preview != "" {
				alert = preview
			} else if sender != "" {
				alert = sender + " sent a message"
			} else {
				alert = "New message"
			}
		} else {
			alert = strings.TrimSpace(p.Preview)
			if alert == "" {
				alert = "New message"
			}
		}
		// Aggregated offline bursts: keep latest preview as body; when many unread,
		// prefer an explicit summary so tray text stays useful without inventing counts.
		if p.UnreadCount > 1 && strings.TrimSpace(p.Preview) != "" {
			alert = fmt.Sprintf("%s (%d)", alert, p.UnreadCount)
		} else if p.UnreadCount > 1 {
			alert = fmt.Sprintf("%d new messages", p.UnreadCount)
		}
	case TypeFriendRequest:
		title = "Friend request"
		if name := strings.TrimSpace(p.UserName); name != "" {
			alert = name + " sent you a friend request"
		} else {
			alert = "You have a new friend request"
		}
	case TypeFriendAccepted:
		title = "Friend request"
		if name := strings.TrimSpace(p.UserName); name != "" {
			alert = name + " accepted your friend request"
		} else {
			alert = "Your friend request was accepted"
		}
	case TypeGroupAdded:
		title = "Group"
		if name := strings.TrimSpace(p.GroupName); name != "" {
			alert = "You were added to " + name
		} else {
			alert = "You were added to a group"
		}
	case TypeGroupRemoved:
		title = "Group"
		if name := strings.TrimSpace(p.GroupName); name != "" {
			alert = "You were removed from " + name
		} else {
			alert = "You were removed from a group"
		}
	case TypeSessionReplaced:
		title = "Security"
		alert = "Signed in on another device"
	default:
		title = "IUQT"
		if p.Type != "" {
			alert = p.Type
		} else {
			alert = "Notification"
		}
	}
	return title, alert
}

// TruncatePreview shortens user-visible preview text for push bodies.
func TruncatePreview(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxPreviewRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxPreviewRunes-1]) + "…"
}

// MessagePreviewText builds a short body for a chat message push.
func MessagePreviewText(messageType, content, filename string) string {
	switch strings.TrimSpace(messageType) {
	case "image":
		return "Photo"
	case "video":
		return "Video"
	case "audio":
		return "Voice message"
	case "document":
		if name := strings.TrimSpace(filename); name != "" {
			return TruncatePreview(name)
		}
		return "Document"
	case "contact":
		if c := strings.TrimSpace(content); c != "" {
			return TruncatePreview(c)
		}
		return "Contact"
	default:
		return TruncatePreview(content)
	}
}

// DisplayName picks the best public name for push titles.
func DisplayName(displayName, username string) string {
	if v := strings.TrimSpace(displayName); v != "" {
		return v
	}
	if v := strings.TrimSpace(username); v != "" {
		return v
	}
	return ""
}
