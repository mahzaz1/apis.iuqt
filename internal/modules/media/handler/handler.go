package handler

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"apis.iuqt/internal/middleware"
	"apis.iuqt/internal/modules/auth/token"
	"apis.iuqt/internal/modules/media/model"
	"apis.iuqt/internal/modules/media/service"
	"apis.iuqt/pkg/utils"
)

const multipartMemory = 1 << 20 // 1 MiB of multipart form metadata/memory

// Handler holds HTTP handlers for media endpoints.
type Handler struct {
	service *service.Service
	tokens  *token.Manager
}

// New creates a media HTTP handler.
func New(svc *service.Service, tokens *token.Manager) *Handler {
	return &Handler{service: svc, tokens: tokens}
}

// RegisterRoutes mounts authenticated media routes on the mux.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/media/upload", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.Upload)))
	mux.Handle("GET /api/v1/media/{media_id}", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.Get)))
	// Public avatar images for <img src> without Bearer (profile purpose only).
	mux.HandleFunc("GET /api/v1/media/public/{media_id}", h.GetPublicProfile)
}

// Upload accepts a single multipart file and stores it for the authenticated user.
func (h *Handler) Upload(w http.ResponseWriter, r *http.Request) {
	ownerID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	maxBytes := h.service.MaxUploadBytes()
	// Cap the raw request body so oversized uploads fail while reading.
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+multipartMemory)

	if err := r.ParseMultipartForm(multipartMemory); err != nil {
		writeUploadParseError(w, err, maxBytes)
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	file, header, err := r.FormFile("file")
	if err != nil {
		utils.Error(w, http.StatusBadRequest, "file is required")
		return
	}
	defer file.Close()

	result, err := h.service.Upload(r.Context(), service.UploadInput{
		OwnerID:          ownerID,
		OriginalFilename: header.Filename,
		Reader:           file,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}

	utils.JSON(w, http.StatusCreated, result)
}

// Get streams a media file to an authorized user (owner or conversation participant).
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	opened, err := h.service.OpenForUser(r.Context(), userID, r.PathValue("media_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	defer opened.Body.Close()

	w.Header().Set("Content-Type", opened.MIMEType)
	w.Header().Set("Content-Length", strconv.FormatInt(opened.FileSize, 10))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	setContentDisposition(w, opened.Category, opened.Filename)
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, opened.Body)
}

// GetPublicProfile streams a profile-purpose image without auth (safe for <img src>).
func (h *Handler) GetPublicProfile(w http.ResponseWriter, r *http.Request) {
	opened, err := h.service.OpenPublicProfile(r.Context(), r.PathValue("media_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	defer opened.Body.Close()

	w.Header().Set("Content-Type", opened.MIMEType)
	w.Header().Set("Content-Length", strconv.FormatInt(opened.FileSize, 10))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	setContentDisposition(w, opened.Category, opened.Filename)
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, opened.Body)
}

func setContentDisposition(w http.ResponseWriter, category, filename string) {
	name := strings.TrimSpace(filename)
	if name == "" {
		name = "download"
	}
	name = filepath.Base(name)
	disposition := "inline"
	if category == model.CategoryDocument {
		disposition = "attachment"
	}
	ascii := sanitizeASCIIFilename(name)
	header := disposition + `; filename="` + ascii + `"`
	if ascii != name {
		header += `; filename*=UTF-8''` + url.PathEscape(name)
	}
	w.Header().Set("Content-Disposition", header)
}

func sanitizeASCIIFilename(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r < unicode.MaxASCII && r >= 0x20 && r != '"' && r != '\\' && r != ';' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "download"
	}
	return out
}

func writeUploadParseError(w http.ResponseWriter, err error, maxBytes int64) {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		utils.Error(w, http.StatusRequestEntityTooLarge, "file too large: maximum size is "+strconv.FormatInt(maxBytes, 10)+" bytes")
		return
	}
	utils.Error(w, http.StatusBadRequest, "invalid multipart form")
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidInput):
		utils.Error(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, service.ErrUnauthorized):
		utils.Error(w, http.StatusUnauthorized, err.Error())
	case errors.Is(err, service.ErrForbidden):
		utils.Error(w, http.StatusForbidden, err.Error())
	case errors.Is(err, service.ErrNotFound):
		utils.Error(w, http.StatusNotFound, err.Error())
	case errors.Is(err, service.ErrUnsupportedType):
		utils.Error(w, http.StatusUnsupportedMediaType, err.Error())
	case errors.Is(err, service.ErrTooLarge):
		utils.Error(w, http.StatusRequestEntityTooLarge, err.Error())
	default:
		utils.Error(w, http.StatusInternalServerError, "internal server error")
	}
}
