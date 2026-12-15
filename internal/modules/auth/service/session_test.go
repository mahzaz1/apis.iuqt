package service_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"apis.iuqt/internal/config"
	"apis.iuqt/internal/database"
	"apis.iuqt/internal/mail"
	"apis.iuqt/internal/middleware"
	"apis.iuqt/internal/modules/auth/otp"
	"apis.iuqt/internal/modules/auth/repository"
	"apis.iuqt/internal/modules/auth/service"
	"apis.iuqt/internal/modules/auth/token"
	"apis.iuqt/internal/modules/regions"

	"github.com/joho/godotenv"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type testHarness struct {
	svc    *service.Service
	repo   *repository.Repository
	tokens *token.Manager
}

func setupHarness(t *testing.T) *testHarness {
	t.Helper()

	loadProjectEnv(t)

	cfg, err := config.Load()
	if err != nil {
		t.Skipf("skipping session tests: config unavailable: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)

	mongoDB, err := database.Connect(ctx, cfg)
	if err != nil {
		t.Skipf("skipping session tests: mongo unavailable: %v", err)
	}
	t.Cleanup(func() {
		_ = mongoDB.Disconnect(context.Background())
	})

	repo := repository.New(mongoDB.Database)
	if err := repo.EnsureIndexes(ctx); err != nil {
		t.Fatalf("ensure indexes: %v", err)
	}

	tokens := token.NewManager(token.Config{
		AccessSecret:  cfg.JWTAccessSecret,
		RefreshSecret: cfg.JWTRefreshSecret,
		AccessTTL:     cfg.JWTAccessTTL,
		RefreshTTL:    cfg.JWTRefreshTTL,
	})
	mailer := mail.NewSMTPSender(mail.Config{})
	svc := service.New(
		repo,
		otp.NewFixedProvider(cfg.DevPhoneOTP),
		tokens,
		regions.NewMapper(regions.DefaultMapping(), cfg.CountryRegionMap),
		mailer,
		service.EmailLimits{
			CodeTTL:        cfg.EmailCodeTTL,
			MaxAttempts:    cfg.EmailCodeMaxAttempts,
			ResendMax:      cfg.EmailResendMax,
			ResendCooldown: cfg.EmailResendCooldown,
		},
	)

	return &testHarness{svc: svc, repo: repo, tokens: tokens}
}

func loadProjectEnv(t *testing.T) {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		return
	}
	root := filepath.Clean(filepath.Join(wd, "..", "..", "..", ".."))
	_ = godotenv.Load(filepath.Join(root, ".env"))
}

func registerAndLogin(t *testing.T, h *testHarness, phone string) (accessToken, refreshToken string) {
	t.Helper()
	ctx := context.Background()

	if _, err := h.svc.StartRegistration(ctx, service.StartRegistrationInput{
		Phone: phone, CountryCode: "+92",
	}); err != nil {
		t.Fatalf("start registration: %v", err)
	}
	if _, err := h.svc.CompleteRegistration(ctx, service.CompleteRegistrationInput{
		Phone: phone, CountryCode: "+92", OTP: "123456",
	}); err != nil {
		t.Fatalf("complete registration: %v", err)
	}
	if _, err := h.svc.StartLogin(ctx, service.StartLoginInput{
		Phone: phone, CountryCode: "+92",
	}); err != nil {
		t.Fatalf("start login: %v", err)
	}
	login, err := h.svc.CompleteLogin(ctx, service.CompleteLoginInput{
		Phone: phone, CountryCode: "+92", OTP: "123456",
	})
	if err != nil {
		t.Fatalf("complete login: %v", err)
	}
	return login.AccessToken, login.RefreshToken
}

func uniquePhone() string {
	return fmt.Sprintf("3%09d", time.Now().UnixNano()%1_000_000_000)
}

func userIDFromAccess(t *testing.T, h *testHarness, access string) bson.ObjectID {
	t.Helper()
	claims, err := h.tokens.ParseAccess(access)
	if err != nil {
		t.Fatalf("parse access: %v", err)
	}
	userID, err := bson.ObjectIDFromHex(claims.UserID)
	if err != nil {
		t.Fatalf("user id: %v", err)
	}
	return userID
}

func TestRefreshValid(t *testing.T) {
	h := setupHarness(t)
	_, refresh := registerAndLogin(t, h, uniquePhone())

	result, err := h.svc.RefreshTokens(context.Background(), service.RefreshInput{RefreshToken: refresh})
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if result.AccessToken == "" || result.RefreshToken == "" {
		t.Fatal("expected new access and refresh tokens")
	}
	if result.RefreshToken == refresh {
		t.Fatal("expected rotated refresh token")
	}
}

func TestRefreshInvalid(t *testing.T) {
	h := setupHarness(t)

	_, err := h.svc.RefreshTokens(context.Background(), service.RefreshInput{
		RefreshToken: "not-a-valid-jwt",
	})
	if !errors.Is(err, service.ErrInvalidRefreshToken) {
		t.Fatalf("expected ErrInvalidRefreshToken, got %v", err)
	}
}

func TestRefreshExpiredSession(t *testing.T) {
	h := setupHarness(t)
	_, refresh := registerAndLogin(t, h, uniquePhone())

	session, err := h.repo.FindSessionByRefreshHash(context.Background(), token.HashToken(refresh))
	if err != nil || session == nil {
		t.Fatalf("find session: %v", err)
	}
	if err := h.repo.SetSessionExpiresAt(context.Background(), session.ID, time.Now().UTC().Add(-time.Minute)); err != nil {
		t.Fatalf("expire session: %v", err)
	}

	_, err = h.svc.RefreshTokens(context.Background(), service.RefreshInput{RefreshToken: refresh})
	if !errors.Is(err, service.ErrSessionExpired) {
		t.Fatalf("expected ErrSessionExpired, got %v", err)
	}
}

func TestRefreshRevokedSession(t *testing.T) {
	h := setupHarness(t)
	access, refresh := registerAndLogin(t, h, uniquePhone())
	userID := userIDFromAccess(t, h, access)

	if _, err := h.svc.Logout(context.Background(), service.LogoutInput{
		UserID:       userID,
		RefreshToken: refresh,
	}); err != nil {
		t.Fatalf("logout: %v", err)
	}

	_, err := h.svc.RefreshTokens(context.Background(), service.RefreshInput{RefreshToken: refresh})
	if !errors.Is(err, service.ErrSessionRevoked) {
		t.Fatalf("expected ErrSessionRevoked, got %v", err)
	}
}

func TestTokenRotation(t *testing.T) {
	h := setupHarness(t)
	_, refresh := registerAndLogin(t, h, uniquePhone())

	rotated, err := h.svc.RefreshTokens(context.Background(), service.RefreshInput{RefreshToken: refresh})
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}

	_, err = h.svc.RefreshTokens(context.Background(), service.RefreshInput{RefreshToken: refresh})
	if !errors.Is(err, service.ErrSessionNotFound) {
		t.Fatalf("old refresh should be invalid after rotation, got %v", err)
	}

	again, err := h.svc.RefreshTokens(context.Background(), service.RefreshInput{RefreshToken: rotated.RefreshToken})
	if err != nil {
		t.Fatalf("new refresh should work: %v", err)
	}
	if again.RefreshToken == "" {
		t.Fatal("expected another rotated refresh token")
	}
}

func TestLogout(t *testing.T) {
	h := setupHarness(t)
	access, refresh := registerAndLogin(t, h, uniquePhone())
	userID := userIDFromAccess(t, h, access)

	result, err := h.svc.Logout(context.Background(), service.LogoutInput{
		UserID:       userID,
		RefreshToken: refresh,
	})
	if err != nil {
		t.Fatalf("logout: %v", err)
	}
	if result.Message == "" {
		t.Fatal("expected logout message")
	}

	_, err = h.svc.RefreshTokens(context.Background(), service.RefreshInput{RefreshToken: refresh})
	if !errors.Is(err, service.ErrSessionRevoked) {
		t.Fatalf("expected ErrSessionRevoked after logout, got %v", err)
	}
}

func TestSingleSessionLoginRevokesPrevious(t *testing.T) {
	h := setupHarness(t)
	phone := uniquePhone()
	access1, refresh1 := registerAndLogin(t, h, phone)
	userID := userIDFromAccess(t, h, access1)

	claims1, err := h.tokens.ParseAccess(access1)
	if err != nil {
		t.Fatalf("parse access1: %v", err)
	}
	if claims1.SessionID == "" {
		t.Fatal("expected session_id on access token")
	}

	if _, err := h.svc.StartLogin(context.Background(), service.StartLoginInput{
		Phone: phone, CountryCode: "+92",
	}); err != nil {
		t.Fatalf("start second login: %v", err)
	}
	login2, err := h.svc.CompleteLogin(context.Background(), service.CompleteLoginInput{
		Phone: phone, CountryCode: "+92", OTP: "123456",
	})
	if err != nil {
		t.Fatalf("second login: %v", err)
	}
	if login2.SessionID == "" || login2.SessionID == claims1.SessionID {
		t.Fatalf("expected a new session id, got %q (old %q)", login2.SessionID, claims1.SessionID)
	}

	active, err := h.repo.CountActiveSessionsForUser(context.Background(), userID)
	if err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if active != 1 {
		t.Fatalf("expected exactly 1 active session, got %d", active)
	}

	_, err = h.svc.RefreshTokens(context.Background(), service.RefreshInput{RefreshToken: refresh1})
	if !errors.Is(err, service.ErrSessionRevoked) {
		t.Fatalf("old refresh should be revoked, got %v", err)
	}

	sid1, err := bson.ObjectIDFromHex(claims1.SessionID)
	if err != nil {
		t.Fatalf("session id: %v", err)
	}
	ok, err := h.repo.IsSessionActive(context.Background(), sid1, userID)
	if err != nil {
		t.Fatalf("IsSessionActive old: %v", err)
	}
	if ok {
		t.Fatal("old session should not be active")
	}

	sid2, err := bson.ObjectIDFromHex(login2.SessionID)
	if err != nil {
		t.Fatalf("session2 id: %v", err)
	}
	ok, err = h.repo.IsSessionActive(context.Background(), sid2, userID)
	if err != nil {
		t.Fatalf("IsSessionActive new: %v", err)
	}
	if !ok {
		t.Fatal("new session should be active")
	}

	refreshed, err := h.svc.RefreshTokens(context.Background(), service.RefreshInput{RefreshToken: login2.RefreshToken})
	if err != nil {
		t.Fatalf("new refresh should work: %v", err)
	}
	if refreshed.SessionID != login2.SessionID {
		t.Fatalf("refresh session_id mismatch: %q vs %q", refreshed.SessionID, login2.SessionID)
	}
}

func TestAccessTokenBoundToSession(t *testing.T) {
	h := setupHarness(t)
	phone := uniquePhone()
	access1, _ := registerAndLogin(t, h, phone)
	userID := userIDFromAccess(t, h, access1)
	claims1, err := h.tokens.ParseAccess(access1)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	sid1, _ := bson.ObjectIDFromHex(claims1.SessionID)

	middleware.SetSessionChecker(h.repo.IsSessionActive)
	t.Cleanup(func() { middleware.SetSessionChecker(nil) })

	if _, err := middleware.AuthenticateAccessToken(context.Background(), h.tokens, access1); err != nil {
		t.Fatalf("first access should work: %v", err)
	}

	if _, err := h.svc.StartLogin(context.Background(), service.StartLoginInput{
		Phone: phone, CountryCode: "+92",
	}); err != nil {
		t.Fatalf("start login: %v", err)
	}
	if _, err := h.svc.CompleteLogin(context.Background(), service.CompleteLoginInput{
		Phone: phone, CountryCode: "+92", OTP: "123456",
	}); err != nil {
		t.Fatalf("second login: %v", err)
	}

	_, err = middleware.AuthenticateAccessToken(context.Background(), h.tokens, access1)
	if err == nil {
		t.Fatal("old access token should fail after session replaced")
	}
	if err.Error() != "session replaced" {
		t.Fatalf("expected session replaced, got %v", err)
	}

	ok, _ := h.repo.IsSessionActive(context.Background(), sid1, userID)
	if ok {
		t.Fatal("old session still active")
	}
}
