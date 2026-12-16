package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"apis.iuqt/internal/modules/media/model"
	"apis.iuqt/internal/modules/media/storage"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type memRepo struct {
	mu        sync.Mutex
	byID      map[string]*model.Media
	insertErr error
}

func newMemRepo() *memRepo {
	return &memRepo{byID: make(map[string]*model.Media)}
}

func (r *memRepo) Insert(ctx context.Context, media *model.Media) error {
	if r.insertErr != nil {
		return r.insertErr
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if media.ID.IsZero() {
		media.ID = bson.NewObjectID()
	}
	cp := *media
	r.byID[media.ID.Hex()] = &cp
	return nil
}

func (r *memRepo) FindByID(ctx context.Context, id bson.ObjectID) (*model.Media, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	media, ok := r.byID[id.Hex()]
	if !ok {
		return nil, nil
	}
	cp := *media
	return &cp, nil
}

type memStorage struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func newMemStorage() *memStorage {
	return &memStorage{objects: make(map[string][]byte)}
}

func (s *memStorage) Save(ctx context.Context, relativePath string, r io.Reader) (*storage.Object, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[relativePath] = data
	return &storage.Object{Path: relativePath, Size: int64(len(data))}, nil
}

func (s *memStorage) Open(ctx context.Context, relativePath string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.objects[relativePath]
	if !ok {
		return nil, errors.New("missing object")
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (s *memStorage) Delete(ctx context.Context, relativePath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, relativePath)
	return nil
}

func (s *memStorage) len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.objects)
}

func TestUploadImageVideoAudio(t *testing.T) {
	t.Parallel()

	owner := bson.NewObjectID()
	repo := newMemRepo()
	store := newMemStorage()
	svc := New(repo, store, Config{MaxUploadBytes: 5 * 1024 * 1024})

	cases := []struct {
		name     string
		filename string
		payload  []byte
		category string
		mime     string
	}{
		{
			name:     "image",
			filename: "photo.jpg",
			payload:  []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10},
			category: model.CategoryImage,
			mime:     "image/jpeg",
		},
		{
			name:     "video",
			filename: "clip.mp4",
			payload:  buildFtyp("isom", []string{"mp41"}),
			category: model.CategoryVideo,
			mime:     "video/mp4",
		},
		{
			name:     "audio",
			filename: "note.wav",
			payload:  []byte("RIFF\x24\x00\x00\x00WAVEfmt "),
			category: model.CategoryAudio,
			mime:     "audio/wav",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result, err := svc.Upload(t.Context(), UploadInput{
				OwnerID:          owner,
				OriginalFilename: tc.filename,
				Reader:           bytes.NewReader(tc.payload),
			})
			if err != nil {
				t.Fatalf("Upload: %v", err)
			}
			if result.Category != tc.category || result.MIMEType != tc.mime {
				t.Fatalf("got %+v", result)
			}
			if result.FileSize != int64(len(tc.payload)) {
				t.Fatalf("file size=%d", result.FileSize)
			}
			if !strings.HasPrefix(result.URL, "/api/v1/media/") {
				t.Fatalf("url=%q", result.URL)
			}
			if strings.Contains(result.URL, "uploads") || strings.Contains(result.MediaID, "/") {
				t.Fatalf("response leaked filesystem path: %+v", result)
			}
		})
	}
}

func TestUploadAcceptsTextDocument(t *testing.T) {
	t.Parallel()

	svc := New(newMemRepo(), newMemStorage(), Config{MaxUploadBytes: 1024})
	result, err := svc.Upload(t.Context(), UploadInput{
		OwnerID:          bson.NewObjectID(),
		OriginalFilename: "notes.txt",
		Reader:           strings.NewReader("hello world"),
	})
	if err != nil {
		t.Fatalf("Upload notes.txt: %v", err)
	}
	if result.Category != model.CategoryDocument || result.MIMEType != "text/plain" {
		t.Fatalf("got %+v", result)
	}
	if result.Filename != "notes.txt" {
		t.Fatalf("filename=%q", result.Filename)
	}
}

func TestUploadRejectsUnsupportedType(t *testing.T) {
	t.Parallel()

	svc := New(newMemRepo(), newMemStorage(), Config{MaxUploadBytes: 1024})
	_, err := svc.Upload(t.Context(), UploadInput{
		OwnerID:          bson.NewObjectID(),
		OriginalFilename: "malware.exe",
		Reader:           strings.NewReader("MZ fake executable"),
	})
	if !errors.Is(err, ErrUnsupportedType) {
		t.Fatalf("expected ErrUnsupportedType, got %v", err)
	}
}

func TestUploadRejectsMisleadingExtension(t *testing.T) {
	t.Parallel()

	svc := New(newMemRepo(), newMemStorage(), Config{MaxUploadBytes: 1024})
	// Client claims JPEG via filename, but payload is plain text.
	_, err := svc.Upload(t.Context(), UploadInput{
		OwnerID:          bson.NewObjectID(),
		OriginalFilename: "fake.jpg",
		Reader:           strings.NewReader("this is not an image"),
	})
	if !errors.Is(err, ErrUnsupportedType) {
		t.Fatalf("expected ErrUnsupportedType, got %v", err)
	}
}

func TestUploadRejectsTooLarge(t *testing.T) {
	t.Parallel()

	svc := New(newMemRepo(), newMemStorage(), Config{MaxUploadBytes: 16})
	payload := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte{0x01}, 32)...)
	_, err := svc.Upload(t.Context(), UploadInput{
		OwnerID:          bson.NewObjectID(),
		OriginalFilename: "big.jpg",
		Reader:           bytes.NewReader(payload),
	})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge, got %v", err)
	}
}

func TestUploadCleansUpWhenMongoInsertFails(t *testing.T) {
	t.Parallel()

	repo := newMemRepo()
	repo.insertErr = errors.New("mongo unavailable")
	store := newMemStorage()
	svc := New(repo, store, Config{MaxUploadBytes: 1024})

	_, err := svc.Upload(t.Context(), UploadInput{
		OwnerID:          bson.NewObjectID(),
		OriginalFilename: "photo.jpg",
		Reader:           bytes.NewReader([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00}),
	})
	if err == nil {
		t.Fatal("expected insert failure")
	}
	if store.len() != 0 {
		t.Fatalf("expected stored file cleanup, remaining=%d", store.len())
	}
}

type fakeAccess struct {
	allowed map[string]bool
}

func (f *fakeAccess) HasSharedMediaMessage(ctx context.Context, userID, mediaID bson.ObjectID) (bool, error) {
	if f == nil || f.allowed == nil {
		return false, nil
	}
	return f.allowed[userID.Hex()+":"+mediaID.Hex()], nil
}

func (f *fakeAccess) UserCanViewGroupImage(ctx context.Context, userID, mediaID bson.ObjectID) (bool, error) {
	if f == nil || f.allowed == nil {
		return false, nil
	}
	return f.allowed["group:"+userID.Hex()+":"+mediaID.Hex()], nil
}

func TestOpenForUserOwnerSharedAndDenied(t *testing.T) {
	t.Parallel()

	owner := bson.NewObjectID()
	receiver := bson.NewObjectID()
	stranger := bson.NewObjectID()
	repo := newMemRepo()
	store := newMemStorage()
	access := &fakeAccess{allowed: map[string]bool{}}
	svc := New(repo, store, Config{MaxUploadBytes: 1024, Access: access})

	uploaded, err := svc.Upload(t.Context(), UploadInput{
		OwnerID:          owner,
		OriginalFilename: "photo.jpg",
		Reader:           bytes.NewReader([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00}),
	})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	mediaOID, err := bson.ObjectIDFromHex(uploaded.MediaID)
	if err != nil {
		t.Fatalf("media id: %v", err)
	}

	opened, err := svc.OpenForUser(t.Context(), owner, uploaded.MediaID)
	if err != nil {
		t.Fatalf("owner open: %v", err)
	}
	_ = opened.Body.Close()

	_, err = svc.OpenForUser(t.Context(), receiver, uploaded.MediaID)
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("unsent media must stay owner-only, got %v", err)
	}

	access.allowed[receiver.Hex()+":"+mediaOID.Hex()] = true
	opened, err = svc.OpenForUser(t.Context(), receiver, uploaded.MediaID)
	if err != nil {
		t.Fatalf("receiver open after shared message: %v", err)
	}
	_ = opened.Body.Close()

	_, err = svc.OpenForUser(t.Context(), stranger, uploaded.MediaID)
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for stranger, got %v", err)
	}

	member := bson.NewObjectID()
	access.allowed["group:"+member.Hex()+":"+mediaOID.Hex()] = true
	opened, err = svc.OpenForUser(t.Context(), member, uploaded.MediaID)
	if err != nil {
		t.Fatalf("group member should open the group profile image: %v", err)
	}
	_ = opened.Body.Close()
}

func TestProfileAvatarPublicAccess(t *testing.T) {
	t.Parallel()

	owner := bson.NewObjectID()
	other := bson.NewObjectID()
	svc := New(newMemRepo(), newMemStorage(), Config{MaxUploadBytes: 1024})

	uploaded, err := svc.Upload(t.Context(), UploadInput{
		OwnerID:          owner,
		OriginalFilename: "avatar.jpg",
		Reader:           bytes.NewReader([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00}),
		Purpose:          model.PurposeProfile,
	})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if !strings.HasPrefix(uploaded.URL, "/api/v1/media/public/") {
		t.Fatalf("expected public profile URL, got %q", uploaded.URL)
	}

	opened, err := svc.OpenForUser(t.Context(), other, uploaded.MediaID)
	if err != nil {
		t.Fatalf("any auth user should open profile media: %v", err)
	}
	_ = opened.Body.Close()

	pub, err := svc.OpenPublicProfile(t.Context(), uploaded.MediaID)
	if err != nil {
		t.Fatalf("public profile open: %v", err)
	}
	_ = pub.Body.Close()
}

func TestSanitizeOriginalFilename(t *testing.T) {
	t.Parallel()

	if got := sanitizeOriginalFilename("../../etc/passwd"); got != "passwd" {
		t.Fatalf("got %q", got)
	}
	if got := sanitizeOriginalFilename(""); got != "upload" {
		t.Fatalf("got %q", got)
	}
}

func buildFtyp(major string, compatible []string) []byte {
	size := 16 + 4*len(compatible)
	buf := make([]byte, size)
	binary.BigEndian.PutUint32(buf[0:4], uint32(size))
	copy(buf[4:8], "ftyp")
	copy(buf[8:12], major)
	offset := 16
	for _, brand := range compatible {
		copy(buf[offset:offset+4], brand)
		offset += 4
	}
	return buf
}
