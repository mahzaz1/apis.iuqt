package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"apis.iuqt/internal/middleware"
	"apis.iuqt/internal/modules/auth/token"
	mediaservice "apis.iuqt/internal/modules/media/service"
	"apis.iuqt/internal/modules/users/service"
	"apis.iuqt/internal/realtime"
	"apis.iuqt/pkg/utils"
)

const avatarMultipartMemory = 1 << 20 // 1 MiB multipart metadata

// Handler holds HTTP handlers for user profile endpoints.
type Handler struct {
	service  *service.Service
	tokens   *token.Manager
	realtime *realtime.Social
	maxBytes int64
}

// New creates a users/profile HTTP handler.
// maxUploadBytes caps avatar uploads (0 uses media default 5 MiB).
func New(svc *service.Service, tokens *token.Manager, maxUploadBytes int64) *Handler {
	if maxUploadBytes <= 0 {
		maxUploadBytes = 5 * 1024 * 1024
	}
	return &Handler{service: svc, tokens: tokens, maxBytes: maxUploadBytes}
}

// SetRealtime attaches live public-profile notifications. Nil leaves HTTP behavior unchanged.
func (h *Handler) SetRealtime(rt *realtime.Social) {
	if h == nil {
		return
	}
	h.realtime = rt
}

type updateProfileRequest struct {
	Username     *string `json:"username"`
	DisplayName  *string `json:"display_name"`
	ProfileImage *string `json:"profile_image"`
	Gender       *string `json:"gender"`
	Address      *string `json:"address"`
}

// RegisterRoutes mounts authenticated profile and user-search routes on the mux.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/profile/me", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.GetMe)))
	mux.Handle("PATCH /api/v1/profile/me", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.UpdateMe)))
	mux.Handle("GET /api/v1/profile/username/check", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.CheckUsername)))
	mux.Handle("GET /api/v1/users/search", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.Search)))
}

// GetMe returns the authenticated user's complete private profile.
func (h *Handler) GetMe(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	profile, err := h.service.GetMyProfile(r.Context(), userID)
	if err != nil {
		writeServiceError(w, err)
		return
	}

	utils.JSON(w, http.StatusOK, profile)
}

// UpdateMe creates or partially updates the authenticated user's profile.
// Accepts application/json for text fields, or multipart/form-data with optional image file ("file").
func (h *Handler) UpdateMe(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	in := service.UpdateProfileInput{UserID: userID}
	var fileCloser io.Closer

	contentType := r.Header.Get("Content-Type")
	if strings.HasPrefix(strings.ToLower(contentType), "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, h.maxBytes+avatarMultipartMemory)
		if err := r.ParseMultipartForm(avatarMultipartMemory); err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				utils.Error(w, http.StatusRequestEntityTooLarge, "file too large: maximum size is "+strconv.FormatInt(h.maxBytes, 10)+" bytes")
				return
			}
			utils.Error(w, http.StatusBadRequest, "invalid multipart form")
			return
		}
		defer func() {
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
		}()

		in.Username = formStringPtr(r, "username")
		in.DisplayName = formStringPtr(r, "display_name")
		in.Gender = formStringPtr(r, "gender")
		in.Address = formStringPtr(r, "address")
		in.ProfileImage = formStringPtr(r, "profile_image")

		file, header, err := r.FormFile("file")
		if err == nil {
			fileCloser = file
			in.AvatarFile = file
			in.AvatarFilename = header.Filename
		} else if !errors.Is(err, http.ErrMissingFile) {
			utils.Error(w, http.StatusBadRequest, "invalid file field")
			return
		}
	} else {
		var req updateProfileRequest
		if err := decodeJSON(r, &req); err != nil {
			utils.Error(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
		in.Username = req.Username
		in.DisplayName = req.DisplayName
		in.ProfileImage = req.ProfileImage
		in.Gender = req.Gender
		in.Address = req.Address
	}

	if fileCloser != nil {
		defer fileCloser.Close()
	}

	profile, err := h.service.UpdateMyProfile(r.Context(), in)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if h.realtime != nil && profilePublicChanged(in) {
		h.realtime.ProfileUpdated(r.Context(), userID, profile.Username, profile.DisplayName, profile.ProfileImage)
	}

	utils.JSON(w, http.StatusOK, profile)
}

func profilePublicChanged(in service.UpdateProfileInput) bool {
	return in.Username != nil || in.DisplayName != nil || in.AvatarFile != nil || in.ProfileImage != nil
}

// CheckUsername reports whether a username is available for the authenticated user.
func (h *Handler) CheckUsername(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	username := r.URL.Query().Get("username")
	result, err := h.service.CheckUsernameAvailability(r.Context(), userID, username)
	if err != nil {
		writeServiceError(w, err)
		return
	}

	utils.JSON(w, http.StatusOK, result)
}

// Search finds another user by username or by phone number + country code.
func (h *Handler) Search(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	query := r.URL.Query()
	result, err := h.service.SearchUsers(r.Context(), service.SearchUsersInput{
		CallerID:    userID,
		Username:    query.Get("username"),
		CountryCode: query.Get("country_code"),
		PhoneNumber: query.Get("phone_number"),
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}

	utils.JSON(w, http.StatusOK, result)
}

func formStringPtr(r *http.Request, key string) *string {
	if r.MultipartForm == nil || r.MultipartForm.Value == nil {
		return nil
	}
	vals, ok := r.MultipartForm.Value[key]
	if !ok || len(vals) == 0 {
		return nil
	}
	v := vals[0]
	return &v
}

func decodeJSON(r *http.Request, dst any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst)
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidInput),
		errors.Is(err, service.ErrProfileIncomplete),
		errors.Is(err, mediaservice.ErrInvalidInput):
		utils.Error(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, service.ErrUserNotFound),
		errors.Is(err, mediaservice.ErrNotFound):
		utils.Error(w, http.StatusNotFound, err.Error())
	case errors.Is(err, service.ErrUsernameTaken):
		utils.Error(w, http.StatusConflict, err.Error())
	case errors.Is(err, mediaservice.ErrUnsupportedType):
		utils.Error(w, http.StatusUnsupportedMediaType, err.Error())
	case errors.Is(err, mediaservice.ErrTooLarge):
		utils.Error(w, http.StatusRequestEntityTooLarge, err.Error())
	case errors.Is(err, mediaservice.ErrUnauthorized):
		utils.Error(w, http.StatusUnauthorized, err.Error())
	case errors.Is(err, mediaservice.ErrForbidden):
		utils.Error(w, http.StatusForbidden, err.Error())
	default:
		utils.Error(w, http.StatusInternalServerError, "internal server error")
	}
}
