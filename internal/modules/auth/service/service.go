package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"apis.iuqt/internal/mail"
	"apis.iuqt/internal/modules/auth/model"
	"apis.iuqt/internal/modules/auth/otp"
	"apis.iuqt/internal/modules/auth/repository"
	"apis.iuqt/internal/modules/auth/token"
	"apis.iuqt/internal/modules/regions"

	"go.mongodb.org/mongo-driver/v2/bson"
)

var (
	// ErrInvalidInput is returned for malformed phone or country code values.
	ErrInvalidInput = errors.New("invalid input")
	// ErrUnsupportedCountryCode is returned when the dialing code is not mapped.
	ErrUnsupportedCountryCode = errors.New("unsupported country code")
	// ErrPhoneAlreadyRegistered is returned when the phone exists in this database.
	ErrPhoneAlreadyRegistered = errors.New("phone number already registered")
	// ErrUserNotFound is returned when login is attempted for an unknown phone.
	ErrUserNotFound = errors.New("user not found")
	// ErrInvalidOTP is returned when OTP verification fails.
	ErrInvalidOTP = errors.New("invalid otp")
)

var phonePattern = regexp.MustCompile(`^[0-9]{7,15}$`)
var countryCodePattern = regexp.MustCompile(`^\+[0-9]{1,4}$`)

// EmailLimits configures email verification code expiration and limits.
type EmailLimits struct {
	CodeTTL        time.Duration
	MaxAttempts    int
	ResendMax      int
	ResendCooldown time.Duration
	LogCodes       bool
}

// SelfConversationBootstrapper creates the permanent notes-to-self chat after signup.
type SelfConversationBootstrapper interface {
	EnsureSelfConversation(ctx context.Context, userID bson.ObjectID) error
}

// Service holds authentication business logic.
type Service struct {
	repo     *repository.Repository
	otp      otp.Provider
	tokens   *token.Manager
	regions  *regions.Mapper
	mailer   mail.Sender
	email    EmailLimits
	selfChat SelfConversationBootstrapper
}

// New creates an auth service.
func New(repo *repository.Repository, otpProvider otp.Provider, tokens *token.Manager, regionMapper *regions.Mapper, mailer mail.Sender, emailLimits EmailLimits) *Service {
	return &Service{
		repo:    repo,
		otp:     otpProvider,
		tokens:  tokens,
		regions: regionMapper,
		mailer:  mailer,
		email:   emailLimits,
	}
}

// SetSelfConversationBootstrapper wires notes-to-self creation after registration.
func (s *Service) SetSelfConversationBootstrapper(b SelfConversationBootstrapper) {
	if s == nil {
		return
	}
	s.selfChat = b
}

// StartRegistrationInput is the phone identity used to begin registration.
type StartRegistrationInput struct {
	Phone       string
	CountryCode string
}

// StartRegistrationResult is returned after a registration OTP has been prepared.
type StartRegistrationResult struct {
	Phone       string `json:"phone"`
	CountryCode string `json:"country_code"`
	HomeCountry string `json:"home_country"`
	HomeRegion  string `json:"home_region"`
	Message     string `json:"message"`
}

// CompleteRegistrationInput verifies OTP and creates the account.
type CompleteRegistrationInput struct {
	Phone       string
	CountryCode string
	OTP         string
}

// StartLoginInput is the phone identity used to begin login.
type StartLoginInput struct {
	Phone       string
	CountryCode string
}

// StartLoginResult is returned after a login OTP has been prepared.
type StartLoginResult struct {
	Phone       string `json:"phone"`
	CountryCode string `json:"country_code"`
	Message     string `json:"message"`
}

// CompleteLoginInput verifies login OTP and authenticates the user.
type CompleteLoginInput struct {
	Phone       string
	CountryCode string
	OTP         string
}

// LoginResult is returned after successful login OTP verification.
type LoginResult struct {
	Message               string      `json:"message"`
	AccessToken           string      `json:"access_token"`
	RefreshToken          string      `json:"refresh_token"`
	AccessTokenExpiresAt  string      `json:"access_token_expires_at"`
	RefreshTokenExpiresAt string      `json:"refresh_token_expires_at"`
	SessionID             string      `json:"session_id"`
	User                  *model.User `json:"user"`
}

// StartRegistration validates the phone identity, resolves home country/region,
// checks local uniqueness, and issues a registration OTP (no SMS in development).
func (s *Service) StartRegistration(ctx context.Context, in StartRegistrationInput) (*StartRegistrationResult, error) {
	phone, countryCode, err := normalizePhoneInput(in.Phone, in.CountryCode)
	if err != nil {
		return nil, err
	}

	assignment, err := s.regions.Resolve(countryCode)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedCountryCode, countryCode)
	}

	existing, err := s.repo.FindByPhone(ctx, countryCode, phone)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, ErrPhoneAlreadyRegistered
	}

	if err := s.otp.Issue(ctx, phone, countryCode, otp.PurposeRegistration); err != nil {
		return nil, fmt.Errorf("issue registration otp: %w", err)
	}

	return &StartRegistrationResult{
		Phone:       phone,
		CountryCode: countryCode,
		HomeCountry: assignment.HomeCountry,
		HomeRegion:  assignment.HomeRegion,
		Message:     "Registration OTP ready. Use the development OTP to complete registration. SMS is not sent in development.",
	}, nil
}

// CompleteRegistration verifies the registration OTP and creates the user account.
func (s *Service) CompleteRegistration(ctx context.Context, in CompleteRegistrationInput) (*model.User, error) {
	phone, countryCode, err := normalizePhoneInput(in.Phone, in.CountryCode)
	if err != nil {
		return nil, err
	}
	code, err := normalizeOTP(in.OTP)
	if err != nil {
		return nil, err
	}

	assignment, err := s.regions.Resolve(countryCode)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedCountryCode, countryCode)
	}

	existing, err := s.repo.FindByPhone(ctx, countryCode, phone)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, ErrPhoneAlreadyRegistered
	}

	if err := s.otp.Verify(ctx, phone, countryCode, code, otp.PurposeRegistration); err != nil {
		return nil, mapOTPError(err)
	}

	user := &model.User{
		PhoneNumber: phone,
		CountryCode: countryCode,
		HomeCountry: assignment.HomeCountry,
		HomeRegion:  assignment.HomeRegion,
	}
	if err := s.repo.CreateUser(ctx, user); err != nil {
		if errors.Is(err, repository.ErrDuplicatePhone) {
			return nil, ErrPhoneAlreadyRegistered
		}
		return nil, err
	}

	if s.selfChat != nil {
		if err := s.selfChat.EnsureSelfConversation(ctx, user.ID); err != nil {
			return nil, fmt.Errorf("ensure self conversation: %w", err)
		}
	}

	return user, nil
}

// StartLogin validates the phone identity for an existing user and issues a login OTP.
func (s *Service) StartLogin(ctx context.Context, in StartLoginInput) (*StartLoginResult, error) {
	phone, countryCode, err := normalizePhoneInput(in.Phone, in.CountryCode)
	if err != nil {
		return nil, err
	}

	user, err := s.repo.FindByPhone(ctx, countryCode, phone)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrUserNotFound
	}

	if err := s.otp.Issue(ctx, phone, countryCode, otp.PurposeLogin); err != nil {
		return nil, fmt.Errorf("issue login otp: %w", err)
	}

	return &StartLoginResult{
		Phone:       phone,
		CountryCode: countryCode,
		Message:     "Login OTP ready. Use the development OTP to complete login. SMS is not sent in development.",
	}, nil
}

// CompleteLogin verifies the login OTP, creates a session, and returns JWT tokens.
func (s *Service) CompleteLogin(ctx context.Context, in CompleteLoginInput) (*LoginResult, error) {
	phone, countryCode, err := normalizePhoneInput(in.Phone, in.CountryCode)
	if err != nil {
		return nil, err
	}
	code, err := normalizeOTP(in.OTP)
	if err != nil {
		return nil, err
	}

	user, err := s.repo.FindByPhone(ctx, countryCode, phone)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrUserNotFound
	}

	// Login verification always uses PurposeLogin — a registration challenge cannot satisfy this.
	if err := s.otp.Verify(ctx, phone, countryCode, code, otp.PurposeLogin); err != nil {
		return nil, mapOTPError(err)
	}

	// Single active session: revoke every previous device before issuing the new one.
	if _, err := s.repo.RevokeAllActiveSessionsForUser(ctx, user.ID); err != nil {
		return nil, err
	}

	sessionID := bson.NewObjectID()
	pair, err := s.tokens.Issue(user.ID, user.HomeRegion, sessionID)
	if err != nil {
		return nil, fmt.Errorf("issue tokens: %w", err)
	}

	session := &model.Session{
		ID:               sessionID,
		UserID:           user.ID,
		HomeRegion:       user.HomeRegion,
		RefreshTokenHash: pair.RefreshTokenHash,
		ExpiresAt:        pair.RefreshTokenExpiresAt,
	}
	if err := s.repo.CreateSession(ctx, session); err != nil {
		return nil, err
	}

	return &LoginResult{
		Message:               "Login successful",
		AccessToken:           pair.AccessToken,
		RefreshToken:          pair.RefreshToken,
		AccessTokenExpiresAt:  pair.AccessTokenExpiresAt.Format("2006-01-02T15:04:05Z07:00"),
		RefreshTokenExpiresAt: pair.RefreshTokenExpiresAt.Format("2006-01-02T15:04:05Z07:00"),
		SessionID:             sessionID.Hex(),
		User:                  user,
	}, nil
}

func normalizePhoneInput(phone, countryCode string) (string, string, error) {
	phone = strings.TrimSpace(phone)
	countryCode = strings.TrimSpace(countryCode)

	if phone == "" || countryCode == "" {
		return "", "", fmt.Errorf("%w: phone and country_code are required", ErrInvalidInput)
	}

	phone = strings.TrimPrefix(phone, "0")
	if strings.HasPrefix(phone, "+") {
		return "", "", fmt.Errorf("%w: phone must be the national number without country code", ErrInvalidInput)
	}
	if !phonePattern.MatchString(phone) {
		return "", "", fmt.Errorf("%w: phone must be 7-15 digits", ErrInvalidInput)
	}

	if !countryCodePattern.MatchString(countryCode) {
		return "", "", fmt.Errorf("%w: country_code must look like +92", ErrInvalidInput)
	}

	return phone, countryCode, nil
}

func normalizeOTP(otpValue string) (string, error) {
	code := strings.TrimSpace(otpValue)
	if code == "" || !isDigits(code) || len(code) != 6 {
		return "", fmt.Errorf("%w: otp must be a 6-digit code", ErrInvalidInput)
	}
	return code, nil
}

func mapOTPError(err error) error {
	if errors.Is(err, otp.ErrInvalidOTP) || errors.Is(err, otp.ErrOTPNotIssued) {
		return ErrInvalidOTP
	}
	return fmt.Errorf("verify otp: %w", err)
}

func isDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}
