package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"

	devicesrepo "apis.iuqt/internal/modules/devices/repository"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// FCMConfig holds Firebase Cloud Messaging setup from environment.
type FCMConfig struct {
	CredentialsFile string
	ProjectID       string
}

// Configured reports whether both FCM_CREDENTIALS_FILE and FCM_PROJECT_ID are set
// and the credentials file exists on disk.
func (c FCMConfig) Configured() bool {
	if strings.TrimSpace(c.CredentialsFile) == "" || strings.TrimSpace(c.ProjectID) == "" {
		return false
	}
	st, err := os.Stat(c.CredentialsFile)
	return err == nil && !st.IsDir()
}

// DeviceTokenSource loads device tokens for users.
type DeviceTokenSource interface {
	ListTokensByUsers(ctx context.Context, userIDs []bson.ObjectID) ([]deviceToken, error)
	DeleteByToken(ctx context.Context, token string) error
}

type deviceToken struct {
	UserID bson.ObjectID
	Token  string
}

// RepoTokenSource adapts devices repository.
type RepoTokenSource struct {
	Repo *devicesrepo.Repository
}

func (s RepoTokenSource) ListTokensByUsers(ctx context.Context, userIDs []bson.ObjectID) ([]deviceToken, error) {
	if s.Repo == nil {
		return nil, nil
	}
	items, err := s.Repo.ListTokensByUsers(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	out := make([]deviceToken, 0, len(items))
	for _, d := range items {
		out = append(out, deviceToken{UserID: d.UserID, Token: d.Token})
	}
	return out, nil
}

func (s RepoTokenSource) DeleteByToken(ctx context.Context, token string) error {
	if s.Repo == nil {
		return nil
	}
	return s.Repo.DeleteByToken(ctx, token)
}

// LoggingPush logs push intents when Firebase is not configured. Used so call
// flows exercise the notifier path without inventing Firebase credentials.
type LoggingPush struct {
	Tokens DeviceTokenSource
}

// SendToUsers logs the payload and target token count. Does not claim delivery.
func (p LoggingPush) SendToUsers(ctx context.Context, userIDs []bson.ObjectID, payload PushPayload) error {
	var n int
	if p.Tokens != nil {
		tokens, err := p.Tokens.ListTokensByUsers(ctx, userIDs)
		if err != nil {
			return err
		}
		n = len(tokens)
	}
	raw, _ := json.Marshal(payload)
	log.Printf("fcm push skipped (credentials not configured): users=%d tokens=%d payload=%s", len(userIDs), n, string(raw))
	return nil
}

// NewPushSender returns a PushSender. Without credentials, returns LoggingPush
// (or NoopPush when tokens is nil). When credentials are present, initializes
// the Firebase Admin SDK; on init failure falls back to LoggingPush.
func NewPushSender(cfg FCMConfig, tokens DeviceTokenSource) (PushSender, string) {
	if !cfg.Configured() {
		if tokens == nil {
			return NoopPush{}, "FCM not configured (set FCM_CREDENTIALS_FILE + FCM_PROJECT_ID); using NoopPush"
		}
		return LoggingPush{Tokens: tokens}, "FCM credentials missing; using LoggingPush (no real delivery)"
	}
	sender, err := NewFirebasePush(context.Background(), cfg, tokens)
	if err != nil {
		fallback := LoggingPush{Tokens: tokens}
		if tokens == nil {
			return NoopPush{}, fmt.Sprintf("FCM init failed (%v); using NoopPush", err)
		}
		return fallback, fmt.Sprintf("FCM init failed (%v); using LoggingPush", err)
	}
	return sender, fmt.Sprintf("FCM Admin SDK configured (project=%s)", cfg.ProjectID)
}
