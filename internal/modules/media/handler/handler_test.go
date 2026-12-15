package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"apis.iuqt/internal/modules/auth/token"
	"apis.iuqt/internal/modules/media/model"
	"apis.iuqt/internal/modules/media/service"
	"apis.iuqt/internal/modules/media/storage"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type stubRepo struct {
	mu   sync.Mutex
	byID map[string]*model.Media
}

func (r *stubRepo) Insert(ctx context.Context, media *model.Media) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.byID == nil {
		r.byID = make(map[string]*model.Media)
	}
	if media.ID.IsZero() {
		media.ID = bson.NewObjectID()
	}
	cp := *media
	r.byID[media.ID.Hex()] = &cp
	return nil
}

func (r *stubRepo) FindByID(ctx context.Context, id bson.ObjectID) (*model.Media, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	media, ok := r.byID[id.Hex()]
	if !ok {
		return nil, nil
	}
	cp := *media
	return &cp, nil
}

func TestUploadRequiresAuthentication(t *testing.T) {
	t.Parallel()

	tokens := token.NewManager(token.Config{
		AccessSecret:  "test-access",
		RefreshSecret: "test-refresh",
		AccessTTL:     time.Hour,
		RefreshTTL:    24 * time.Hour,
	})
	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	svc := service.New(&stubRepo{}, store, service.Config{MaxUploadBytes: 1024})
	h := New(svc, tokens)

	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "photo.jpg")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = part.Write([]byte{0xFF, 0xD8, 0xFF, 0xE0})
	_ = writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/media/upload", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestUploadAndOwnerGet(t *testing.T) {
	t.Parallel()

	tokens := token.NewManager(token.Config{
		AccessSecret:  "test-access",
		RefreshSecret: "test-refresh",
		AccessTTL:     time.Hour,
		RefreshTTL:    24 * time.Hour,
	})
	ownerID := bson.NewObjectID()
	pair, err := tokens.Issue(ownerID, "sg", bson.NewObjectID())
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	svc := service.New(&stubRepo{}, store, service.Config{MaxUploadBytes: 1024})
	h := New(svc, tokens)

	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	payload := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "photo.jpg")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = part.Write(payload)
	_ = writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/media/upload", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status=%d body=%s", rec.Code, rec.Body.String())
	}

	var uploaded struct {
		MediaID  string `json:"media_id"`
		Category string `json:"category"`
		MIMEType string `json:"mime_type"`
		URL      string `json:"url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &uploaded); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if uploaded.MediaID == "" || uploaded.Category != model.CategoryImage || uploaded.MIMEType != "image/jpeg" {
		t.Fatalf("unexpected upload response: %+v", uploaded)
	}

	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/media/"+uploaded.MediaID, nil)
	getReq.Header.Set("Authorization", "Bearer "+pair.AccessToken)
	getRec := httptest.NewRecorder()
	mux.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("get status=%d body=%s", getRec.Code, getRec.Body.String())
	}
	got, err := io.ReadAll(getRec.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("downloaded bytes mismatch")
	}
}
