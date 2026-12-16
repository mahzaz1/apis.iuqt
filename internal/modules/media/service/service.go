package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"apis.iuqt/internal/modules/media/detect"
	"apis.iuqt/internal/modules/media/model"
	"apis.iuqt/internal/modules/media/storage"

	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
)

var (
	// ErrInvalidInput is returned for malformed upload requests.
	ErrInvalidInput = errors.New("invalid input")
	// ErrUnauthorized is returned when authentication context is missing.
	ErrUnauthorized = errors.New("unauthorized")
	// ErrForbidden is returned when the caller cannot access the media.
	ErrForbidden = errors.New("forbidden")
	// ErrNotFound is returned when media metadata is missing.
	ErrNotFound = errors.New("media not found")
	// ErrUnsupportedType is returned for unidentified or disallowed file content.
	ErrUnsupportedType = errors.New("unsupported media type")
	// ErrTooLarge is returned when the upload exceeds the configured size limit.
	ErrTooLarge = errors.New("file too large")
)

// MediaRepository persists media metadata.
type MediaRepository interface {
	Insert(ctx context.Context, media *model.Media) error
	FindByID(ctx context.Context, id bson.ObjectID) (*model.Media, error)
}

// SharedAccessChecker reports whether a user may access media because it was
// attached to a message in a conversation they participate in.
type SharedAccessChecker interface {
	HasSharedMediaMessage(ctx context.Context, userID, mediaID bson.ObjectID) (bool, error)
}

// GroupImageChecker reports whether media is the profile image of a group the user can see.
type GroupImageChecker interface {
	UserCanViewGroupImage(ctx context.Context, userID, mediaID bson.ObjectID) (bool, error)
}

// Service holds media upload and authorized retrieval logic.
type Service struct {
	repo     MediaRepository
	store    storage.Storage
	access   SharedAccessChecker
	maxBytes int64
}

// Config configures the media service.
type Config struct {
	MaxUploadBytes int64
	Access         SharedAccessChecker
}

// New creates a media service.
func New(repo MediaRepository, store storage.Storage, cfg Config) *Service {
	maxBytes := cfg.MaxUploadBytes
	if maxBytes <= 0 {
		maxBytes = 5 * 1024 * 1024
	}
	return &Service{
		repo:     repo,
		store:    store,
		access:   cfg.Access,
		maxBytes: maxBytes,
	}
}

// MaxUploadBytes returns the configured upload size limit.
func (s *Service) MaxUploadBytes() int64 {
	return s.maxBytes
}

// UploadInput is an authenticated single-file upload command.
type UploadInput struct {
	OwnerID          bson.ObjectID
	OriginalFilename string
	Reader           io.Reader
	// Purpose is optional. Use model.PurposeProfile for avatars (any auth user may download).
	Purpose string
}

// UploadResult is the API-safe upload response.
type UploadResult struct {
	MediaID  string `json:"media_id"`
	Category string `json:"category"`
	MIMEType string `json:"mime_type"`
	FileSize int64  `json:"file_size"`
	Filename string `json:"filename,omitempty"`
	URL      string `json:"url"`
}

// OpenResult is an owner-authorized media open result.
type OpenResult struct {
	Media    *model.Media
	Body     io.ReadCloser
	MIMEType string
	FileSize int64
	Category string
	MediaID  string
	Filename string
}

// Upload validates content, stores the file, and persists metadata.
func (s *Service) Upload(ctx context.Context, in UploadInput) (*UploadResult, error) {
	if in.OwnerID.IsZero() {
		return nil, ErrUnauthorized
	}
	if in.Reader == nil {
		return nil, fmt.Errorf("%w: file is required", ErrInvalidInput)
	}

	originalName := sanitizeOriginalFilename(in.OriginalFilename)

	limited := &countLimitReader{r: in.Reader, max: s.maxBytes}
	header := make([]byte, detect.SniffSize)
	n, err := io.ReadFull(limited, header)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		if errors.Is(err, errReadLimitExceeded) {
			return nil, fmt.Errorf("%w: maximum size is %d bytes", ErrTooLarge, s.maxBytes)
		}
		return nil, fmt.Errorf("read upload: %w", err)
	}
	header = header[:n]
	if len(header) == 0 {
		return nil, fmt.Errorf("%w: empty file", ErrInvalidInput)
	}

	detected, err := detect.Detect(header, originalName)
	if err != nil {
		if errors.Is(err, detect.ErrUnsupportedType) {
			return nil, fmt.Errorf("%w: %v", ErrUnsupportedType, err)
		}
		return nil, err
	}

	storedName := uuid.NewString() + detected.Ext
	reader := io.MultiReader(bytes.NewReader(header), limited)

	saved, err := s.store.Save(ctx, storedName, reader)
	if err != nil {
		if errors.Is(err, errReadLimitExceeded) || errors.Is(err, ErrTooLarge) {
			_ = s.store.Delete(context.Background(), storedName)
			return nil, fmt.Errorf("%w: maximum size is %d bytes", ErrTooLarge, s.maxBytes)
		}
		return nil, err
	}

	purpose := strings.TrimSpace(in.Purpose)
	if purpose != "" && purpose != model.PurposeProfile {
		return nil, fmt.Errorf("%w: unsupported media purpose", ErrInvalidInput)
	}

	media := &model.Media{
		OwnerID:          in.OwnerID,
		Category:         detected.Category,
		Purpose:          purpose,
		OriginalFilename: originalName,
		StoredFilename:   storedName,
		MIMEType:         detected.MIMEType,
		FileSize:         saved.Size,
		StorageProvider:  model.StorageProviderLocal,
		StoragePath:      saved.Path,
		CreatedAt:        time.Now().UTC(),
	}

	if err := s.repo.Insert(ctx, media); err != nil {
		_ = s.store.Delete(context.Background(), saved.Path)
		return nil, err
	}

	url := mediaURL(media.ID)
	if purpose == model.PurposeProfile {
		url = profileMediaURL(media.ID)
	}

	return &UploadResult{
		MediaID:  media.ID.Hex(),
		Category: media.Category,
		MIMEType: media.MIMEType,
		FileSize: media.FileSize,
		Filename: media.OriginalFilename,
		URL:      url,
	}, nil
}

// OpenForOwner loads media metadata and opens the blob for the owner only.
// Prefer OpenForUser when conversation-participant access should be allowed.
func (s *Service) OpenForOwner(ctx context.Context, ownerID bson.ObjectID, mediaID string) (*OpenResult, error) {
	return s.OpenForUser(ctx, ownerID, mediaID)
}

// OpenForUser opens media for the uploader, or for a conversation participant
// when that media has been attached to a message they can see.
// Unsent uploads remain owner-only. Access is derived from persisted message
// data, not from any client-supplied conversation ID.
func (s *Service) OpenForUser(ctx context.Context, userID bson.ObjectID, mediaID string) (*OpenResult, error) {
	if userID.IsZero() {
		return nil, ErrUnauthorized
	}
	oid, err := parseObjectID(mediaID, "media_id")
	if err != nil {
		return nil, err
	}

	media, err := s.repo.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	if media == nil {
		return nil, ErrNotFound
	}

	if media.OwnerID != userID {
		// Profile avatars are readable by any authenticated user (friends lists, chat headers).
		if media.Purpose == model.PurposeProfile {
			// allowed
		} else {
			allowed := false
			if s.access != nil {
				allowed, err = s.access.HasSharedMediaMessage(ctx, userID, oid)
				if err != nil {
					return nil, err
				}
				if !allowed {
					if images, ok := s.access.(GroupImageChecker); ok {
						allowed, err = images.UserCanViewGroupImage(ctx, userID, oid)
						if err != nil {
							return nil, err
						}
					}
				}
			}
			if !allowed {
				return nil, ErrForbidden
			}
		}
	}

	body, err := s.store.Open(ctx, media.StoragePath)
	if err != nil {
		return nil, err
	}

	return &OpenResult{
		Media:    media,
		Body:     body,
		MIMEType: media.MIMEType,
		FileSize: media.FileSize,
		Category: media.Category,
		MediaID:  media.ID.Hex(),
		Filename: openFilename(media),
	}, nil
}

func mediaURL(id bson.ObjectID) string {
	return "/api/v1/media/" + id.Hex()
}

func profileMediaURL(id bson.ObjectID) string {
	return "/api/v1/media/public/" + id.Hex()
}

// OpenPublicProfile opens a profile-purpose image for unauthenticated img tags.
func (s *Service) OpenPublicProfile(ctx context.Context, mediaID string) (*OpenResult, error) {
	oid, err := parseObjectID(mediaID, "media_id")
	if err != nil {
		return nil, err
	}
	media, err := s.repo.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	if media == nil {
		return nil, ErrNotFound
	}
	if media.Purpose != model.PurposeProfile || media.Category != model.CategoryImage {
		return nil, ErrForbidden
	}
	body, err := s.store.Open(ctx, media.StoragePath)
	if err != nil {
		return nil, err
	}
	return &OpenResult{
		Media:    media,
		Body:     body,
		MIMEType: media.MIMEType,
		FileSize: media.FileSize,
		Category: media.Category,
		MediaID:  media.ID.Hex(),
		Filename: openFilename(media),
	}, nil
}

func parseObjectID(raw, field string) (bson.ObjectID, error) {
	if strings.TrimSpace(raw) == "" {
		return bson.ObjectID{}, fmt.Errorf("%w: %s is required", ErrInvalidInput, field)
	}
	oid, err := bson.ObjectIDFromHex(raw)
	if err != nil {
		return bson.ObjectID{}, fmt.Errorf("%w: %s must be a valid ObjectID", ErrInvalidInput, field)
	}
	return oid, nil
}

func openFilename(media *model.Media) string {
	if media == nil {
		return "download"
	}
	if name := strings.TrimSpace(media.OriginalFilename); name != "" {
		return name
	}
	if name := strings.TrimSpace(media.StoredFilename); name != "" {
		return name
	}
	return "download"
}

func sanitizeOriginalFilename(name string) string {
	name = strings.TrimSpace(name)
	name = filepath.Base(name)
	name = strings.ReplaceAll(name, "\x00", "")
	if name == "." || name == ".." || name == string(filepath.Separator) {
		return "upload"
	}
	if name == "" || !utf8.ValidString(name) {
		return "upload"
	}
	// Keep original name for metadata only; never use it as a storage path.
	if len(name) > 255 {
		name = name[:255]
	}
	return name
}

var errReadLimitExceeded = errors.New("read limit exceeded")

type countLimitReader struct {
	r        io.Reader
	max      int64
	read     int64
	overflow bool
}

func (c *countLimitReader) Read(p []byte) (int, error) {
	if c.overflow {
		return 0, errReadLimitExceeded
	}
	if c.read >= c.max {
		// Probe one more byte to distinguish exact-limit from overflow.
		var one [1]byte
		n, err := c.r.Read(one[:])
		if n > 0 {
			c.overflow = true
			return 0, errReadLimitExceeded
		}
		return 0, err
	}

	remaining := c.max - c.read
	if int64(len(p)) > remaining {
		p = p[:remaining]
	}
	n, err := c.r.Read(p)
	c.read += int64(n)
	if err != nil {
		return n, err
	}
	if c.read >= c.max {
		var one [1]byte
		m, readErr := c.r.Read(one[:])
		if m > 0 {
			c.overflow = true
			return n, errReadLimitExceeded
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return n, readErr
		}
	}
	return n, nil
}
