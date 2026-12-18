package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	devicesrepo "apis.iuqt/internal/modules/devices/repository"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// FCMConfig holds Firebase Cloud Messaging setup from environment.
type FCMConfig struct {
	CredentialsFile string
	ProjectID       string
	// Required when true: missing or invalid credentials are a hard startup error
	// (no silent LoggingPush). Used for production/staging.
	Required bool
}

// Configured reports whether both FCM_CREDENTIALS_FILE and FCM_PROJECT_ID are set
// and the credentials file exists on disk.
func (c FCMConfig) Configured() bool {
	path := c.resolvedCredentialsFile()
	if path == "" || strings.TrimSpace(c.ProjectID) == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func (c FCMConfig) resolvedCredentialsFile() string {
	raw := strings.TrimSpace(c.CredentialsFile)
	if raw == "" {
		return ""
	}
	if filepath.IsAbs(raw) {
		return raw
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return raw
	}
	return abs
}

// WithResolvedPath returns a copy with CredentialsFile expanded to an absolute path.
func (c FCMConfig) WithResolvedPath() FCMConfig {
	out := c
	out.CredentialsFile = c.resolvedCredentialsFile()
	return out
}

// DeviceTokenSource loads device tokens for users.
type DeviceTokenSource interface {
	ListTokensByUsers(ctx context.Context, userIDs []bson.ObjectID) ([]deviceToken, error)
	DeleteByToken(ctx context.Context, token string) error
}

type deviceToken struct {
	UserID   bson.ObjectID
	Token    string
	Platform string // android | ios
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
		out = append(out, deviceToken{
			UserID:   d.UserID,
			Token:    d.Token,
			Platform: strings.ToLower(strings.TrimSpace(d.Platform)),
		})
	}
	return out, nil
}

func (s RepoTokenSource) DeleteByToken(ctx context.Context, token string) error {
	if s.Repo == nil {
		return nil
	}
	return s.Repo.DeleteByToken(ctx, token)
}

// LoggingPush logs push intents when no real push provider is configured.
// Used in local/dev only when FCM is not required.
type LoggingPush struct {
	Tokens DeviceTokenSource
}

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
	log.Printf("push skipped (no provider configured): users=%d tokens=%d payload=%s", len(userIDs), n, string(raw))
	return nil
}

// NewPushSender returns a PushSender.
// When FCM is configured, returns FirebasePush.
// When cfg.Required is true and credentials are missing/invalid, returns an error
// (no silent LoggingPush). Non-required environments may use LoggingPush/NoopPush.
// FCM HTTP accept/send success never marks chat messages delivered — only client ACK does.
func NewPushSender(ctx context.Context, cfg FCMConfig, tokens DeviceTokenSource) (PushSender, string, error) {
	cfg = cfg.WithResolvedPath()
	if cfg.Configured() {
		sender, err := NewFirebasePush(ctx, cfg, tokens)
		if err != nil {
			note := fmt.Sprintf("FCM init failed project=%s: %v", strings.TrimSpace(cfg.ProjectID), err)
			if cfg.Required {
				return nil, note, fmt.Errorf("FCM required but initialization failed: %w", err)
			}
			return nil, note, err
		}
		note := fmt.Sprintf("FCM ready provider=fcm project=%s credentials=%s", strings.TrimSpace(cfg.ProjectID), filepath.Base(cfg.CredentialsFile))
		return sender, note, nil
	}

	incomplete := strings.TrimSpace(cfg.ProjectID) != "" || strings.TrimSpace(cfg.CredentialsFile) != ""
	note := "FCM not configured"
	if incomplete {
		note = fmt.Sprintf(
			"FCM incomplete (project=%q credentials=%q); set FCM_PROJECT_ID and a readable FCM_CREDENTIALS_FILE",
			strings.TrimSpace(cfg.ProjectID), strings.TrimSpace(cfg.CredentialsFile),
		)
	}
	if cfg.Required {
		return nil, note, fmt.Errorf("%s (FCM is required for APP_ENV production/staging)", note)
	}
	if tokens == nil {
		return NoopPush{}, note + "; using NoopPush", nil
	}
	return LoggingPush{Tokens: tokens}, note + "; using LoggingPush", nil
}
