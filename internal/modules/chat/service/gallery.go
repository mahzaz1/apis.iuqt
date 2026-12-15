package service

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"apis.iuqt/internal/modules/chat/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

const (
	defaultGalleryLimit = int64(40)
	maxGalleryLimit     = int64(100)
)

// extractHTTPURLs finds http(s) links in message text (WhatsApp Links tab).
var extractHTTPURLs = regexp.MustCompile(`(?i)https?://[^\s<>"']+`)

// ConversationMediaCounts is the tab badge counts for a conversation media gallery.
type ConversationMediaCounts struct {
	Image    int64 `json:"image"`
	Video    int64 `json:"video"`
	Audio    int64 `json:"audio"`
	Document int64 `json:"document"`
	Links    int64 `json:"links"`
}

// ConversationMediaItem is one row in a media gallery tab.
type ConversationMediaItem struct {
	MessageID       string         `json:"message_id"`
	MessageType     string         `json:"message_type"`
	MediaID         *string        `json:"media_id,omitempty"`
	URL             *string        `json:"url,omitempty"`
	LinkURL         *string        `json:"link_url,omitempty"`
	ContentPreview  *string        `json:"content_preview,omitempty"`
	Filename        *string        `json:"filename,omitempty"`
	MIMEType        *string        `json:"mime_type,omitempty"`
	FileSize        *int64         `json:"file_size,omitempty"`
	DurationSeconds *int           `json:"duration_seconds,omitempty"`
	SenderID        string         `json:"sender_id"`
	Sender          *MessageSender `json:"sender,omitempty"`
	CreatedAt       time.Time      `json:"created_at"`
	Cursor          string         `json:"cursor"`
}

// ConversationMediaResponse is the WhatsApp-style media gallery page.
type ConversationMediaResponse struct {
	ConversationID string                   `json:"conversation_id"`
	Type           string                   `json:"type"`
	Counts         *ConversationMediaCounts `json:"counts,omitempty"`
	Items          []ConversationMediaItem  `json:"items"`
	Limit          int64                    `json:"limit"`
	NextCursor     *string                  `json:"next_cursor"`
	HasMore        bool                     `json:"has_more"`
}

// ListConversationMediaInput lists media for one conversation tab.
type ListConversationMediaInput struct {
	UserID         bson.ObjectID
	ConversationID string
	// Type is image | video | audio | document | links
	Type string
	// LimitRaw optional page size.
	LimitRaw string
	// CursorRaw exclusive "before" cursor (older page).
	CursorRaw string
	// IncludeCountsRaw "1"/"true" to attach tab counts (default true when cursor empty).
	IncludeCountsRaw string
}

// ListConversationMedia returns one gallery tab page for a conversation the user can read.
func (s *Service) ListConversationMedia(ctx context.Context, in ListConversationMediaInput) (*ConversationMediaResponse, error) {
	conversationID, err := parseObjectID(in.ConversationID, "conversation_id")
	if err != nil {
		return nil, err
	}
	galleryType, err := normalizeGalleryType(in.Type)
	if err != nil {
		return nil, err
	}
	limit, err := parseLimit(in.LimitRaw, defaultGalleryLimit, maxGalleryLimit)
	if err != nil {
		return nil, err
	}
	cursor, err := decodeMessageCursor(in.CursorRaw)
	if err != nil {
		return nil, fmt.Errorf("%w: cursor is invalid", ErrInvalidInput)
	}

	conv, err := s.chat.FindConversationByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if conv, err = s.authorizeConversationAccess(ctx, conv, in.UserID); err != nil {
		return nil, err
	}
	_ = conv

	includeCounts := shouldIncludeGalleryCounts(in.IncludeCountsRaw, in.CursorRaw == "")

	var (
		rows    []model.Message
		hasMore bool
	)
	if galleryType == model.GalleryTypeLinks {
		rows, err = s.chat.ListConversationLinkMessages(ctx, conversationID, in.UserID, cursor, limit+1)
	} else {
		rows, err = s.chat.ListConversationMediaByTypes(ctx, conversationID, in.UserID, []string{galleryType}, cursor, limit+1)
	}
	if err != nil {
		return nil, err
	}
	if int64(len(rows)) > limit {
		hasMore = true
		rows = rows[:limit]
	}

	items, err := s.toGalleryItems(ctx, galleryType, rows)
	if err != nil {
		return nil, err
	}

	resp := &ConversationMediaResponse{
		ConversationID: conversationID.Hex(),
		Type:           galleryType,
		Items:          items,
		Limit:          limit,
		HasMore:        hasMore,
	}
	if hasMore && len(rows) > 0 {
		last := rows[len(rows)-1]
		c := encodeMessageCursor(last.CreatedAt, last.ID)
		resp.NextCursor = &c
	}
	if includeCounts {
		counts, err := s.conversationMediaCounts(ctx, conversationID, in.UserID)
		if err != nil {
			return nil, err
		}
		resp.Counts = counts
	}
	return resp, nil
}

func (s *Service) conversationMediaCounts(ctx context.Context, conversationID, viewerID bson.ObjectID) (*ConversationMediaCounts, error) {
	image, err := s.chat.CountConversationMediaByTypes(ctx, conversationID, viewerID, []string{model.MessageTypeImage})
	if err != nil {
		return nil, err
	}
	video, err := s.chat.CountConversationMediaByTypes(ctx, conversationID, viewerID, []string{model.MessageTypeVideo})
	if err != nil {
		return nil, err
	}
	audio, err := s.chat.CountConversationMediaByTypes(ctx, conversationID, viewerID, []string{model.MessageTypeAudio})
	if err != nil {
		return nil, err
	}
	document, err := s.chat.CountConversationMediaByTypes(ctx, conversationID, viewerID, []string{model.MessageTypeDocument})
	if err != nil {
		return nil, err
	}
	links, err := s.chat.CountConversationLinkMessages(ctx, conversationID, viewerID)
	if err != nil {
		return nil, err
	}
	return &ConversationMediaCounts{
		Image:    image,
		Video:    video,
		Audio:    audio,
		Document: document,
		Links:    links,
	}, nil
}

func (s *Service) toGalleryItems(ctx context.Context, galleryType string, rows []model.Message) ([]ConversationMediaItem, error) {
	if len(rows) == 0 {
		return []ConversationMediaItem{}, nil
	}

	senderIDs := make([]bson.ObjectID, 0, len(rows))
	seen := map[string]struct{}{}
	for _, msg := range rows {
		key := msg.SenderID.Hex()
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		senderIDs = append(senderIDs, msg.SenderID)
	}
	users, err := s.usersByID(ctx, senderIDs)
	if err != nil {
		return nil, err
	}

	out := make([]ConversationMediaItem, 0, len(rows))
	for _, msg := range rows {
		if galleryType == model.GalleryTypeLinks {
			urls := extractURLsFromContent(msg.Content)
			if len(urls) == 0 {
				continue
			}
			preview := truncateReplyContent(msg.Content)
			for _, link := range urls {
				item := ConversationMediaItem{
					MessageID:   msg.ID.Hex(),
					MessageType: model.GalleryTypeLinks,
					LinkURL:     optionalString(link),
					SenderID:    msg.SenderID.Hex(),
					Sender:      toMessageSender(msg.SenderID, users[msg.SenderID.Hex()]),
					CreatedAt:   msg.CreatedAt,
					Cursor:      encodeMessageCursor(msg.CreatedAt, msg.ID),
				}
				if preview != "" {
					item.ContentPreview = optionalString(preview)
				}
				out = append(out, item)
			}
			continue
		}

		item := ConversationMediaItem{
			MessageID:       msg.ID.Hex(),
			MessageType:     msg.MessageType,
			MediaID:         mediaIDString(msg.MediaID),
			DurationSeconds: cloneIntPtr(msg.DurationSeconds),
			SenderID:        msg.SenderID.Hex(),
			Sender:          toMessageSender(msg.SenderID, users[msg.SenderID.Hex()]),
			CreatedAt:       msg.CreatedAt,
			Cursor:          encodeMessageCursor(msg.CreatedAt, msg.ID),
		}
		if item.MediaID != nil {
			item.URL = mediaURLString(*item.MediaID)
			if s.media != nil {
				if media, err := s.media.FindByID(ctx, *msg.MediaID); err != nil {
					return nil, err
				} else if media != nil {
					if media.OriginalFilename != "" {
						item.Filename = optionalString(media.OriginalFilename)
					}
					if media.MIMEType != "" {
						item.MIMEType = optionalString(media.MIMEType)
					}
					if media.FileSize > 0 {
						sz := media.FileSize
						item.FileSize = &sz
					}
				}
			}
		}
		out = append(out, item)
	}
	return out, nil
}

func normalizeGalleryType(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case model.GalleryTypeImage, model.GalleryTypeVideo, model.GalleryTypeAudio, model.GalleryTypeDocument, model.GalleryTypeLinks:
		return strings.ToLower(strings.TrimSpace(raw)), nil
	case "":
		return "", fmt.Errorf("%w: type is required (image|video|audio|document|links)", ErrInvalidInput)
	default:
		return "", fmt.Errorf("%w: type must be image, video, audio, document, or links", ErrInvalidInput)
	}
}

func shouldIncludeGalleryCounts(raw string, defaultWhenEmptyCursor bool) bool {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "1", "true", "yes":
		return true
	case "0", "false", "no":
		return false
	default:
		return defaultWhenEmptyCursor
	}
}

func extractURLsFromContent(content string) []string {
	matches := extractHTTPURLs.FindAllString(content, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([]string, 0, len(matches))
	seen := map[string]struct{}{}
	for _, raw := range matches {
		cleaned := trimURLTrailingPunct(raw)
		if cleaned == "" {
			continue
		}
		u, err := url.Parse(cleaned)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			continue
		}
		if _, ok := seen[cleaned]; ok {
			continue
		}
		seen[cleaned] = struct{}{}
		out = append(out, cleaned)
	}
	return out
}

func trimURLTrailingPunct(raw string) string {
	s := strings.TrimSpace(raw)
	for len(s) > 0 {
		last := s[len(s)-1]
		switch last {
		case '.', ',', ';', ':', '!', '?', ')', ']', '}', '"', '\'':
			s = s[:len(s)-1]
		default:
			return s
		}
	}
	return s
}
