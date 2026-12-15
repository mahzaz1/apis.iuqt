package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"apis.iuqt/internal/middleware"
	"apis.iuqt/internal/modules/auth/service"
	"apis.iuqt/internal/modules/auth/token"
	"apis.iuqt/pkg/utils"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// SessionReplacedFunc notifies older device sockets that this account logged in elsewhere.
type SessionReplacedFunc func(userID bson.ObjectID, activeSessionID string)

// Handler holds HTTP handlers for authentication endpoints.
type Handler struct {
	service          *service.Service
	tokens           *token.Manager
	onSessionReplace SessionReplacedFunc
}

// New creates an auth HTTP handler.
func New(svc *service.Service, tokens *token.Manager) *Handler {
	return &Handler{service: svc, tokens: tokens}
}

// SetSessionReplacedHook wires realtime kick for single-session login.
func (h *Handler) SetSessionReplacedHook(fn SessionReplacedFunc) {
	h.onSessionReplace = fn
}

type phoneRequest struct {
	Phone       string `json:"phone"`
	CountryCode string `json:"country_code"`
}

type verifyOTPRequest struct {
	Phone       string `json:"phone"`
	CountryCode string `json:"country_code"`
	OTP         string `json:"otp"`
}

type bindEmailRequest struct {
	Email string `json:"email"`
}

type verifyEmailRequest struct {
	Code string `json:"code"`
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

type logoutRequest struct {
	RefreshToken string `json:"refresh_token"`
}

// RegisterRoutes mounts authentication routes on the mux.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/auth/register", h.StartRegister)
	mux.HandleFunc("POST /api/v1/auth/register/verify", h.VerifyRegister)
	mux.HandleFunc("POST /api/v1/auth/login", h.StartLogin)
	mux.HandleFunc("POST /api/v1/auth/login/verify", h.VerifyLogin)
	mux.HandleFunc("POST /api/v1/auth/refresh", h.Refresh)

	mux.Handle("GET /api/v1/auth/me", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.Me)))
	mux.Handle("POST /api/v1/auth/logout", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.Logout)))
	mux.Handle("POST /api/v1/auth/email/bind", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.BindEmail)))
	mux.Handle("POST /api/v1/auth/email/verify", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.VerifyEmail)))
	mux.Handle("POST /api/v1/auth/email/resend-code", middleware.RequireAccess(h.tokens, http.HandlerFunc(h.ResendEmailCode)))
}

// StartRegister begins phone registration and prepares a registration OTP.
func (h *Handler) StartRegister(w http.ResponseWriter, r *http.Request) {
	var req phoneRequest
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.service.StartRegistration(r.Context(), service.StartRegistrationInput{
		Phone:       req.Phone,
		CountryCode: req.CountryCode,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}

	utils.JSON(w, http.StatusOK, result)
}

// VerifyRegister verifies the registration OTP and creates the user account.
func (h *Handler) VerifyRegister(w http.ResponseWriter, r *http.Request) {
	var req verifyOTPRequest
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	user, err := h.service.CompleteRegistration(r.Context(), service.CompleteRegistrationInput{
		Phone:       req.Phone,
		CountryCode: req.CountryCode,
		OTP:         req.OTP,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}

	utils.JSON(w, http.StatusCreated, map[string]any{
		"message": "Registration successful",
		"user":    user,
	})
}

// StartLogin begins phone login and prepares a login OTP for an existing user.
func (h *Handler) StartLogin(w http.ResponseWriter, r *http.Request) {
	var req phoneRequest
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.service.StartLogin(r.Context(), service.StartLoginInput{
		Phone:       req.Phone,
		CountryCode: req.CountryCode,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}

	utils.JSON(w, http.StatusOK, result)
}

// VerifyLogin verifies the login OTP and returns JWT access and refresh tokens.
func (h *Handler) VerifyLogin(w http.ResponseWriter, r *http.Request) {
	var req verifyOTPRequest
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.service.CompleteLogin(r.Context(), service.CompleteLoginInput{
		Phone:       req.Phone,
		CountryCode: req.CountryCode,
		OTP:         req.OTP,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}

	// Kick older sockets after sessions are revoked and the new session exists.
	if h.onSessionReplace != nil && result.User != nil && result.SessionID != "" {
		h.onSessionReplace(result.User.ID, result.SessionID)
	}

	utils.JSON(w, http.StatusOK, result)
}

// Me returns the authenticated user's profile.
func (h *Handler) Me(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	profile, err := h.service.GetProfile(r.Context(), userID)
	if err != nil {
		writeServiceError(w, err)
		return
	}

	utils.JSON(w, http.StatusOK, profile)
}

// Refresh rotates access and refresh tokens using a valid refresh token.
func (h *Handler) Refresh(w http.ResponseWriter, r *http.Request) {
	var req refreshRequest
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.service.RefreshTokens(r.Context(), service.RefreshInput{
		RefreshToken: req.RefreshToken,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}

	utils.JSON(w, http.StatusOK, result)
}

// Logout revokes the authenticated user's session identified by refresh token.
func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req logoutRequest
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.service.Logout(r.Context(), service.LogoutInput{
		UserID:       userID,
		RefreshToken: req.RefreshToken,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}

	utils.JSON(w, http.StatusOK, result)
}

// BindEmail starts optional email binding for the authenticated user.
func (h *Handler) BindEmail(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req bindEmailRequest
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.service.BindEmail(r.Context(), service.BindEmailInput{
		UserID: userID,
		Email:  req.Email,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}

	utils.JSON(w, http.StatusOK, result)
}

// VerifyEmail verifies the pending email with a code.
func (h *Handler) VerifyEmail(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req verifyEmailRequest
	if err := decodeJSON(r, &req); err != nil {
		utils.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	result, err := h.service.VerifyEmail(r.Context(), service.VerifyEmailInput{
		UserID: userID,
		Code:   req.Code,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}

	utils.JSON(w, http.StatusOK, result)
}

// ResendEmailCode resends the pending email verification code.
func (h *Handler) ResendEmailCode(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserIDFromContext(r.Context())
	if !ok {
		utils.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	result, err := h.service.ResendEmailCode(r.Context(), service.ResendEmailCodeInput{
		UserID: userID,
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
		errors.Is(err, service.ErrUnsupportedCountryCode):
		utils.Error(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, service.ErrInvalidOTP),
		errors.Is(err, service.ErrEmailCodeInvalid),
		errors.Is(err, service.ErrEmailCodeExpired),
		errors.Is(err, service.ErrEmailAttemptsExceeded),
		errors.Is(err, service.ErrInvalidRefreshToken),
		errors.Is(err, service.ErrSessionExpired),
		errors.Is(err, service.ErrSessionRevoked):
		utils.Error(w, http.StatusUnauthorized, err.Error())
	case errors.Is(err, service.ErrSessionForbidden):
		utils.Error(w, http.StatusForbidden, err.Error())
	case errors.Is(err, service.ErrUserNotFound),
		errors.Is(err, service.ErrEmailNotPending),
		errors.Is(err, service.ErrSessionNotFound):
		utils.Error(w, http.StatusNotFound, err.Error())
	case errors.Is(err, service.ErrPhoneAlreadyRegistered),
		errors.Is(err, service.ErrEmailAlreadyBound),
		errors.Is(err, service.ErrEmailAlreadyVerified),
		errors.Is(err, service.ErrEmailResendLimited):
		utils.Error(w, http.StatusConflict, err.Error())
	case errors.Is(err, service.ErrEmailNotConfigured),
		errors.Is(err, service.ErrEmailSendFailed):
		utils.Error(w, http.StatusServiceUnavailable, err.Error())
	default:
		utils.Error(w, http.StatusInternalServerError, "internal server error")
	}
}
