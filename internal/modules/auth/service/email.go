package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net/mail"
	"strings"
	"time"

	"apis.iuqt/internal/modules/auth/model"
	"apis.iuqt/internal/modules/auth/repository"

	"go.mongodb.org/mongo-driver/v2/bson"
)

var (
	// ErrEmailAlreadyBound is returned when the email belongs to another account.
	ErrEmailAlreadyBound = errors.New("email already bound to another account")
	// ErrEmailAlreadyVerified is returned when the user already verified an email.
	ErrEmailAlreadyVerified = errors.New("email already verified")
	// ErrEmailNotPending is returned when there is no pending email to verify/resend.
	ErrEmailNotPending = errors.New("no pending email to verify")
	// ErrEmailCodeExpired is returned when the verification code has expired.
	ErrEmailCodeExpired = errors.New("email verification code expired")
	// ErrEmailCodeInvalid is returned when the verification code is wrong.
	ErrEmailCodeInvalid = errors.New("invalid email verification code")
	// ErrEmailAttemptsExceeded is returned when too many verify attempts were made.
	ErrEmailAttemptsExceeded = errors.New("email verification attempts exceeded")
	// ErrEmailResendLimited is returned when resend limits/cooldown are hit.
	ErrEmailResendLimited = errors.New("email resend limit reached")
	// ErrEmailNotConfigured is returned when SMTP is not configured.
	ErrEmailNotConfigured = errors.New("email service is not configured")
	// ErrEmailSendFailed is returned when SMTP send fails.
	ErrEmailSendFailed = errors.New("failed to send verification email")
)

// BindEmailInput binds an email to the authenticated phone account.
type BindEmailInput struct {
	UserID bson.ObjectID
	Email  string
}

// VerifyEmailInput verifies a pending email with a code.
type VerifyEmailInput struct {
	UserID bson.ObjectID
	Code   string
}

// ResendEmailCodeInput resends the pending email verification code.
type ResendEmailCodeInput struct {
	UserID bson.ObjectID
}

// EmailActionResult is a simple status response for email endpoints.
type EmailActionResult struct {
	Message       string `json:"message"`
	Email         string `json:"email,omitempty"`
	EmailVerified bool   `json:"email_verified"`
}

// BindEmail attaches an email to the user and sends a verification code.
func (s *Service) BindEmail(ctx context.Context, in BindEmailInput) (*EmailActionResult, error) {
	email, err := normalizeEmail(in.Email)
	if err != nil {
		return nil, err
	}

	user, err := s.repo.FindByID(ctx, in.UserID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrUserNotFound
	}
	if user.EmailVerified && user.Email != "" {
		if user.Email == email {
			return &EmailActionResult{
				Message:       "Email is already verified",
				Email:         user.Email,
				EmailVerified: true,
			}, nil
		}
		return nil, fmt.Errorf("%w for this account", ErrEmailAlreadyVerified)
	}

	existing, err := s.repo.FindByEmail(ctx, email)
	if err != nil {
		return nil, err
	}
	if existing != nil && existing.ID != in.UserID {
		return nil, ErrEmailAlreadyBound
	}

	if err := s.repo.SetUserEmail(ctx, in.UserID, email); err != nil {
		if errors.Is(err, repository.ErrDuplicateEmail) {
			return nil, ErrEmailAlreadyBound
		}
		return nil, err
	}

	if err := s.issueAndSendEmailCode(ctx, in.UserID, email, true); err != nil {
		return nil, err
	}

	return &EmailActionResult{
		Message:       "Verification code sent to email",
		Email:         email,
		EmailVerified: false,
	}, nil
}

// VerifyEmail verifies the pending email using the submitted code.
func (s *Service) VerifyEmail(ctx context.Context, in VerifyEmailInput) (*EmailActionResult, error) {
	codeValue, err := normalizeOTP(in.Code)
	if err != nil {
		return nil, err
	}

	user, err := s.repo.FindByID(ctx, in.UserID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrUserNotFound
	}
	if user.Email == "" {
		return nil, ErrEmailNotPending
	}
	if user.EmailVerified {
		return &EmailActionResult{
			Message:       "Email is already verified",
			Email:         user.Email,
			EmailVerified: true,
		}, nil
	}

	record, err := s.repo.FindEmailCodeByUserID(ctx, in.UserID)
	if err != nil {
		return nil, err
	}
	if record == nil {
		return nil, ErrEmailNotPending
	}
	if time.Now().UTC().After(record.ExpiresAt) {
		return nil, ErrEmailCodeExpired
	}
	if record.Attempts >= s.email.MaxAttempts {
		return nil, ErrEmailAttemptsExceeded
	}
	if record.Email != user.Email {
		return nil, ErrEmailNotPending
	}

	if hashEmailCode(codeValue) != record.CodeHash {
		_ = s.repo.IncrementEmailCodeAttempts(ctx, in.UserID)
		return nil, ErrEmailCodeInvalid
	}

	if err := s.repo.MarkEmailVerified(ctx, in.UserID, user.Email); err != nil {
		if errors.Is(err, repository.ErrUserNotFound) {
			return nil, ErrUserNotFound
		}
		return nil, err
	}
	_ = s.repo.DeleteEmailCode(ctx, in.UserID)

	return &EmailActionResult{
		Message:       "Email verified successfully",
		Email:         user.Email,
		EmailVerified: true,
	}, nil
}

// ResendEmailCode sends a new verification code for the pending email.
func (s *Service) ResendEmailCode(ctx context.Context, in ResendEmailCodeInput) (*EmailActionResult, error) {
	user, err := s.repo.FindByID(ctx, in.UserID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrUserNotFound
	}
	if user.Email == "" || user.EmailVerified {
		return nil, ErrEmailNotPending
	}

	if err := s.issueAndSendEmailCode(ctx, in.UserID, user.Email, false); err != nil {
		return nil, err
	}

	return &EmailActionResult{
		Message:       "Verification code resent to email",
		Email:         user.Email,
		EmailVerified: false,
	}, nil
}

func (s *Service) issueAndSendEmailCode(ctx context.Context, userID bson.ObjectID, email string, resetSendCount bool) error {
	if s.mailer == nil || !s.mailer.Configured() {
		return fmt.Errorf("%w: set SMTP_HOST, SMTP_PORT, SMTP_USER/GMAIL_USER, SMTP_PASSWORD/GMAIL_APP_PASSWORD, EMAIL_FROM", ErrEmailNotConfigured)
	}

	now := time.Now().UTC()
	existing, err := s.repo.FindEmailCodeByUserID(ctx, userID)
	if err != nil {
		return err
	}

	sendCount := 1
	if existing != nil && !resetSendCount {
		if existing.SendCount >= s.email.ResendMax {
			return ErrEmailResendLimited
		}
		if !existing.LastSentAt.IsZero() && now.Sub(existing.LastSentAt) < s.email.ResendCooldown {
			return fmt.Errorf("%w: wait before requesting another code", ErrEmailResendLimited)
		}
		sendCount = existing.SendCount + 1
	}

	plainCode, err := generateNumericCode(6)
	if err != nil {
		return fmt.Errorf("generate email code: %w", err)
	}

	record := &model.EmailVerificationCode{
		UserID:     userID,
		Email:      email,
		CodeHash:   hashEmailCode(plainCode),
		Attempts:   0,
		SendCount:  sendCount,
		ExpiresAt:  now.Add(s.email.CodeTTL),
		LastSentAt: now,
	}
	if existing != nil {
		record.ID = existing.ID
		record.CreatedAt = existing.CreatedAt
	}

	if err := s.repo.UpsertEmailCode(ctx, record); err != nil {
		return err
	}

	subject := "IUQT email verification code"
	body := fmt.Sprintf("Your IUQT verification code is %s.\n\nThis code expires in %s.\nIf you did not request this, ignore this email.\n", plainCode, s.email.CodeTTL)
	if err := s.mailer.Send(email, subject, body); err != nil {
		return fmt.Errorf("%w: %v", ErrEmailSendFailed, err)
	}
	if s.email.LogCodes {
		log.Printf("development email verification code for %s: %s", email, plainCode)
	}
	return nil
}

func normalizeEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if email == "" {
		return "", fmt.Errorf("%w: email is required", ErrInvalidInput)
	}
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email || !strings.Contains(email, ".") {
		return "", fmt.Errorf("%w: invalid email address", ErrInvalidInput)
	}
	return email, nil
}

func hashEmailCode(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

func generateNumericCode(length int) (string, error) {
	var b strings.Builder
	b.Grow(length)
	for i := 0; i < length; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", err
		}
		b.WriteByte(byte('0' + n.Int64()))
	}
	return b.String(), nil
}
