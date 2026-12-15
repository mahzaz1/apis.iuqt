package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"apis.iuqt/internal/modules/auth/repository"
	"apis.iuqt/internal/modules/auth/token"

	"go.mongodb.org/mongo-driver/v2/bson"
)

var (
	// ErrInvalidRefreshToken is returned when the refresh JWT is invalid.
	ErrInvalidRefreshToken = errors.New("invalid refresh token")
	// ErrSessionNotFound is returned when no matching session exists.
	ErrSessionNotFound = errors.New("session not found")
	// ErrSessionExpired is returned when the stored session has expired.
	ErrSessionExpired = errors.New("session expired")
	// ErrSessionRevoked is returned when the session was revoked (e.g. logout).
	ErrSessionRevoked = errors.New("session revoked")
	// ErrSessionForbidden is returned when the session belongs to another user.
	ErrSessionForbidden = errors.New("session forbidden")
)

// RefreshInput rotates tokens using a valid refresh token.
type RefreshInput struct {
	RefreshToken string
}

// RefreshResult is returned after a successful token refresh.
type RefreshResult struct {
	Message               string `json:"message"`
	AccessToken           string `json:"access_token"`
	RefreshToken          string `json:"refresh_token"`
	AccessTokenExpiresAt  string `json:"access_token_expires_at"`
	RefreshTokenExpiresAt string `json:"refresh_token_expires_at"`
	SessionID             string `json:"session_id"`
}

// LogoutInput revokes the caller's session identified by refresh token.
type LogoutInput struct {
	UserID       bson.ObjectID
	RefreshToken string
}

// LogoutResult confirms session revocation.
type LogoutResult struct {
	Message string `json:"message"`
}

// RefreshTokens validates the refresh token and session, then rotates tokens.
func (s *Service) RefreshTokens(ctx context.Context, in RefreshInput) (*RefreshResult, error) {
	raw := strings.TrimSpace(in.RefreshToken)
	if raw == "" {
		return nil, fmt.Errorf("%w: refresh_token is required", ErrInvalidInput)
	}

	claims, err := s.tokens.ParseRefresh(raw)
	if err != nil {
		return nil, ErrInvalidRefreshToken
	}

	userID, err := bson.ObjectIDFromHex(claims.UserID)
	if err != nil {
		return nil, ErrInvalidRefreshToken
	}

	session, err := s.repo.FindSessionByRefreshHash(ctx, token.HashToken(raw))
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, ErrSessionNotFound
	}
	if session.UserID != userID {
		return nil, ErrSessionForbidden
	}
	if err := validateSessionActive(session.RevokedAt, session.ExpiresAt); err != nil {
		return nil, err
	}

	pair, err := s.tokens.Issue(session.UserID, session.HomeRegion, session.ID)
	if err != nil {
		return nil, fmt.Errorf("issue tokens: %w", err)
	}

	if err := s.repo.RotateSession(ctx, session.ID, session.UserID, pair.RefreshTokenHash, pair.RefreshTokenExpiresAt); err != nil {
		return nil, mapSessionRepoError(err)
	}

	return &RefreshResult{
		Message:               "Token refreshed",
		AccessToken:           pair.AccessToken,
		RefreshToken:          pair.RefreshToken,
		AccessTokenExpiresAt:  pair.AccessTokenExpiresAt.Format(time.RFC3339),
		RefreshTokenExpiresAt: pair.RefreshTokenExpiresAt.Format(time.RFC3339),
		SessionID:             session.ID.Hex(),
	}, nil
}

// Logout revokes the authenticated user's session identified by refresh token.
func (s *Service) Logout(ctx context.Context, in LogoutInput) (*LogoutResult, error) {
	raw := strings.TrimSpace(in.RefreshToken)
	if raw == "" {
		return nil, fmt.Errorf("%w: refresh_token is required", ErrInvalidInput)
	}

	// Signature/type check without requiring unexpired JWT so logout still works near expiry.
	claims, err := s.tokens.ParseRefreshUnverifiedExpiry(raw)
	if err != nil {
		return nil, ErrInvalidRefreshToken
	}
	claimUserID, err := bson.ObjectIDFromHex(claims.UserID)
	if err != nil {
		return nil, ErrInvalidRefreshToken
	}
	if claimUserID != in.UserID {
		return nil, ErrSessionForbidden
	}

	session, err := s.repo.FindSessionByRefreshHash(ctx, token.HashToken(raw))
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, ErrSessionNotFound
	}
	if session.UserID != in.UserID {
		return nil, ErrSessionForbidden
	}
	if session.RevokedAt != nil {
		return nil, ErrSessionRevoked
	}

	if err := s.repo.RevokeSession(ctx, session.ID, in.UserID); err != nil {
		return nil, mapSessionRepoError(err)
	}

	return &LogoutResult{Message: "Logout successful"}, nil
}

func validateSessionActive(revokedAt *time.Time, expiresAt time.Time) error {
	if revokedAt != nil {
		return ErrSessionRevoked
	}
	if time.Now().UTC().After(expiresAt) {
		return ErrSessionExpired
	}
	return nil
}

func mapSessionRepoError(err error) error {
	switch {
	case errors.Is(err, repository.ErrSessionNotFound):
		return ErrSessionNotFound
	case errors.Is(err, repository.ErrSessionRevoked):
		return ErrSessionRevoked
	case errors.Is(err, repository.ErrSessionForbidden):
		return ErrSessionForbidden
	default:
		return err
	}
}
