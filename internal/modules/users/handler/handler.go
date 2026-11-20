package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"apis.iuqt/internal/middleware"
	"apis.iuqt/internal/modules/auth/token"
	"apis.iuqt/internal/modules/users/service"
	"apis.iuqt/pkg/utils"
)

// Handler holds HTTP handlers for user profile endpoints.
type Handler struct {
	service *service.Service
	tokens  *token.Manager
}

// New creates a users/profile HTTP handler.
func New(svc *service.Service, tokens *token.Manager) *Handler {
	return &Handler{service: svc, tokens: tokens}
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
func (h *Handler) UpdateMe(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req updateProfileRequest
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	profile, err := h.service.UpdateMyProfile(r.Context(), service.UpdateProfileInput{
		UserID:       userID,
		Username:     req.Username,
		DisplayName:  req.DisplayName,
		ProfileImage: req.ProfileImage,
		Gender:       req.Gender,
		Address:      req.Address,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}

	utils.JSON(w, http.StatusOK, profile)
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

func decodeJSON(r *http.Request, dst any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst)
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidInput),
		errors.Is(err, service.ErrProfileIncomplete):
		utils.Error(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, service.ErrUserNotFound):
		utils.Error(w, http.StatusNotFound, err.Error())
	case errors.Is(err, service.ErrUsernameTaken):
		utils.Error(w, http.StatusConflict, err.Error())
	default:
		utils.Error(w, http.StatusInternalServerError, "internal server error")
	}
}
