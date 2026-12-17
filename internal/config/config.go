package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"apis.iuqt/internal/modules/regions"

	"github.com/joho/godotenv"
)

// Config holds application configuration loaded from environment variables.
// Secrets must never be hardcoded.
type Config struct {
	AppEnv   string
	HTTPAddr string
	Region   string

	MongoURI string
	MongoDB  string

	RedisAddr string

	// ServerInstanceID identifies this process in distributed presence records.
	// Generated at startup when SERVER_INSTANCE_ID is empty.
	ServerInstanceID string

	// PresenceTTL is the Redis TTL for each WebSocket connection presence key.
	PresenceTTL time.Duration
	// PresenceHeartbeat is how often local connections refresh Redis presence
	// (aligned with WebSocket ping cadence).
	PresenceHeartbeat time.Duration

	NATSURL string

	JWTAccessSecret  string
	JWTRefreshSecret string
	JWTAccessTTL     time.Duration
	JWTRefreshTTL    time.Duration

	// DevPhoneOTP is the fixed development phone OTP. No SMS is sent while this flow is active.
	DevPhoneOTP string

	// CountryRegionMap holds optional overrides for dialing-code → country/region assignment.
	CountryRegionMap map[string]regions.Assignment

	SMTPHost     string
	SMTPPort     string
	SMTPUser     string
	SMTPPassword string
	EmailFrom    string

	EmailCodeTTL         time.Duration
	EmailCodeMaxAttempts int
	EmailResendMax       int
	EmailResendCooldown  time.Duration

	// MediaMaxUploadBytes is the maximum accepted upload size per file.
	MediaMaxUploadBytes int64
	// MediaUploadDir is the local directory used by the local storage provider.
	MediaUploadDir string

	// LiveKit Cloud credentials (backend only; never expose API secret to clients).
	LiveKitURL       string
	LiveKitAPIKey    string
	LiveKitAPISecret string
	LiveKitTokenTTL  time.Duration

	// CallRingTimeout is how long a call stays in ringing before missed.
	CallRingTimeout time.Duration
	// CallDisconnectGrace is how long to wait after LiveKit leave before ending 1:1.
	CallDisconnectGrace time.Duration

	// JPush (Jiguang) server push — AppKey + Master Secret from the console.
	JPushAppKey         string
	JPushMasterSecret   string
	JPushAPNsProduction bool
	// JPushCallbackURL public HTTPS URL for 送达回执 (VIP; must match JPush console).
	JPushCallbackURL string
	// JPushRequired when true refuses silent LoggingPush fallback (B1).
	JPushRequired bool
}

// Load reads configuration from the environment.
// In local development it also loads variables from a .env file when present.
func Load() (*Config, error) {
	_ = godotenv.Load()

	overrides, err := regions.ParseOverrides(os.Getenv("COUNTRY_REGION_MAP"))
	if err != nil {
		return nil, fmt.Errorf("COUNTRY_REGION_MAP: %w", err)
	}

	accessTTL, err := parseDuration(getEnv("JWT_ACCESS_TTL", "60m"))
	if err != nil {
		return nil, fmt.Errorf("JWT_ACCESS_TTL: %w", err)
	}
	refreshTTL, err := parseDuration(getEnv("JWT_REFRESH_TTL", "168h"))
	if err != nil {
		return nil, fmt.Errorf("JWT_REFRESH_TTL: %w", err)
	}

	emailCodeTTL, err := parseDuration(getEnv("EMAIL_CODE_TTL", "10m"))
	if err != nil {
		return nil, fmt.Errorf("EMAIL_CODE_TTL: %w", err)
	}
	emailResendCooldown, err := parseDuration(getEnv("EMAIL_RESEND_COOLDOWN", "60s"))
	if err != nil {
		return nil, fmt.Errorf("EMAIL_RESEND_COOLDOWN: %w", err)
	}
	emailMaxAttempts, err := parseInt(getEnv("EMAIL_CODE_MAX_ATTEMPTS", "5"))
	if err != nil {
		return nil, fmt.Errorf("EMAIL_CODE_MAX_ATTEMPTS: %w", err)
	}
	emailResendMax, err := parseInt(getEnv("EMAIL_RESEND_MAX", "5"))
	if err != nil {
		return nil, fmt.Errorf("EMAIL_RESEND_MAX: %w", err)
	}

	presenceTTL, err := parseDuration(getEnv("PRESENCE_TTL", "90s"))
	if err != nil {
		return nil, fmt.Errorf("PRESENCE_TTL: %w", err)
	}
	presenceHeartbeat, err := parseDuration(getEnv("PRESENCE_HEARTBEAT", "45s"))
	if err != nil {
		return nil, fmt.Errorf("PRESENCE_HEARTBEAT: %w", err)
	}

	mediaMaxUploadMB, err := parseInt(getEnv("MEDIA_MAX_UPLOAD_SIZE_MB", "5"))
	if err != nil {
		return nil, fmt.Errorf("MEDIA_MAX_UPLOAD_SIZE_MB: %w", err)
	}

	liveKitTokenTTL, err := parseDuration(getEnv("LIVEKIT_TOKEN_TTL", "1h"))
	if err != nil {
		return nil, fmt.Errorf("LIVEKIT_TOKEN_TTL: %w", err)
	}
	callRingTimeout, err := parseDuration(getEnv("CALL_RING_TIMEOUT", "45s"))
	if err != nil {
		return nil, fmt.Errorf("CALL_RING_TIMEOUT: %w", err)
	}
	callDisconnectGrace, err := parseDuration(getEnv("CALL_DISCONNECT_GRACE", "60s"))
	if err != nil {
		return nil, fmt.Errorf("CALL_DISCONNECT_GRACE: %w", err)
	}

	smtpUser := firstNonEmpty(os.Getenv("SMTP_USER"), os.Getenv("GMAIL_USER"))
	smtpPassword := firstNonEmpty(os.Getenv("SMTP_PASSWORD"), os.Getenv("GMAIL_APP_PASSWORD"))
	emailFrom := firstNonEmpty(os.Getenv("EMAIL_FROM"), smtpUser)

	cfg := &Config{
		AppEnv:   getEnv("APP_ENV", "development"),
		HTTPAddr: getEnv("HTTP_ADDR", ":8080"),
		Region:   os.Getenv("REGION"),

		MongoURI: os.Getenv("MONGO_URI"),
		MongoDB:  getEnv("MONGO_DB", "iuqt"),

		RedisAddr: getEnv("REDIS_ADDR", "localhost:6379"),

		ServerInstanceID:  strings.TrimSpace(os.Getenv("SERVER_INSTANCE_ID")),
		PresenceTTL:       presenceTTL,
		PresenceHeartbeat: presenceHeartbeat,

		NATSURL: getEnv("NATS_URL", "nats://localhost:4222"),

		JWTAccessSecret:  os.Getenv("JWT_ACCESS_SECRET"),
		JWTRefreshSecret: os.Getenv("JWT_REFRESH_SECRET"),
		JWTAccessTTL:     accessTTL,
		JWTRefreshTTL:    refreshTTL,

		DevPhoneOTP:      getEnv("DEV_PHONE_OTP", "123456"),
		CountryRegionMap: overrides,

		SMTPHost:     getEnv("SMTP_HOST", "smtp.gmail.com"),
		SMTPPort:     getEnv("SMTP_PORT", "587"),
		SMTPUser:     smtpUser,
		SMTPPassword: smtpPassword,
		EmailFrom:    emailFrom,

		EmailCodeTTL:         emailCodeTTL,
		EmailCodeMaxAttempts: emailMaxAttempts,
		EmailResendMax:       emailResendMax,
		EmailResendCooldown:  emailResendCooldown,

		MediaMaxUploadBytes: int64(mediaMaxUploadMB) * 1024 * 1024,
		MediaUploadDir:      getEnv("MEDIA_UPLOAD_DIR", "uploads/media"),

		LiveKitURL:       strings.TrimSpace(os.Getenv("LIVEKIT_URL")),
		LiveKitAPIKey:    strings.TrimSpace(os.Getenv("LIVEKIT_API_KEY")),
		LiveKitAPISecret: strings.TrimSpace(os.Getenv("LIVEKIT_API_SECRET")),
		LiveKitTokenTTL:  liveKitTokenTTL,

		CallRingTimeout:     callRingTimeout,
		CallDisconnectGrace: callDisconnectGrace,

		JPushAppKey:         strings.TrimSpace(os.Getenv("JPUSH_APP_KEY")),
		JPushMasterSecret:   strings.TrimSpace(os.Getenv("JPUSH_MASTER_SECRET")),
		JPushAPNsProduction: envBool("JPUSH_APNS_PRODUCTION", false),
		JPushCallbackURL:    strings.TrimSpace(os.Getenv("JPUSH_CALLBACK_URL")),
		JPushRequired:       envBool("JPUSH_REQUIRED", false),
	}
	// Production defaults to requiring real JPush unless explicitly disabled.
	if !envBoolSet("JPUSH_REQUIRED") {
		env := strings.ToLower(cfg.AppEnv)
		if env == "production" || env == "prod" {
			cfg.JPushRequired = true
		}
	}

	if cfg.Region == "" {
		return nil, fmt.Errorf("REGION is required")
	}
	if cfg.MongoURI == "" {
		return nil, fmt.Errorf("MONGO_URI is required")
	}
	if cfg.MongoDB == "" {
		return nil, fmt.Errorf("MONGO_DB is required")
	}
	if cfg.DevPhoneOTP == "" {
		return nil, fmt.Errorf("DEV_PHONE_OTP is required")
	}
	if cfg.JWTAccessSecret == "" {
		return nil, fmt.Errorf("JWT_ACCESS_SECRET is required")
	}
	if cfg.JWTRefreshSecret == "" {
		return nil, fmt.Errorf("JWT_REFRESH_SECRET is required")
	}
	if cfg.JWTAccessTTL <= 0 {
		return nil, fmt.Errorf("JWT_ACCESS_TTL must be positive")
	}
	if cfg.JWTRefreshTTL <= 0 {
		return nil, fmt.Errorf("JWT_REFRESH_TTL must be positive")
	}
	if cfg.EmailCodeTTL <= 0 {
		return nil, fmt.Errorf("EMAIL_CODE_TTL must be positive")
	}
	if cfg.EmailCodeMaxAttempts <= 0 {
		return nil, fmt.Errorf("EMAIL_CODE_MAX_ATTEMPTS must be positive")
	}
	if cfg.EmailResendMax <= 0 {
		return nil, fmt.Errorf("EMAIL_RESEND_MAX must be positive")
	}
	if cfg.EmailResendCooldown < 0 {
		return nil, fmt.Errorf("EMAIL_RESEND_COOLDOWN must not be negative")
	}
	if cfg.PresenceTTL <= 0 {
		return nil, fmt.Errorf("PRESENCE_TTL must be positive")
	}
	if cfg.PresenceHeartbeat <= 0 {
		return nil, fmt.Errorf("PRESENCE_HEARTBEAT must be positive")
	}
	if cfg.PresenceHeartbeat >= cfg.PresenceTTL {
		return nil, fmt.Errorf("PRESENCE_HEARTBEAT must be less than PRESENCE_TTL")
	}
	if mediaMaxUploadMB <= 0 {
		return nil, fmt.Errorf("MEDIA_MAX_UPLOAD_SIZE_MB must be positive")
	}
	if strings.TrimSpace(cfg.MediaUploadDir) == "" {
		return nil, fmt.Errorf("MEDIA_UPLOAD_DIR is required")
	}
	if cfg.LiveKitTokenTTL <= 0 {
		return nil, fmt.Errorf("LIVEKIT_TOKEN_TTL must be positive")
	}
	if cfg.CallRingTimeout <= 0 {
		return nil, fmt.Errorf("CALL_RING_TIMEOUT must be positive")
	}
	if cfg.CallDisconnectGrace < 0 {
		return nil, fmt.Errorf("CALL_DISCONNECT_GRACE must not be negative")
	}
	// LiveKit credentials are optional at boot so local unit tests and non-call
	// routes keep working; call APIs return 503 when the client is not configured.

	return cfg, nil
}

// LiveKitConfigured reports whether LiveKit credentials are present.
func (c *Config) LiveKitConfigured() bool {
	if c == nil {
		return false
	}
	return c.LiveKitURL != "" && c.LiveKitAPIKey != "" && c.LiveKitAPISecret != ""
}

func getEnv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	switch strings.ToLower(raw) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func envBoolSet(key string) bool {
	return strings.TrimSpace(os.Getenv(key)) != ""
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}

func parseDuration(raw string) (time.Duration, error) {
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q: %w", raw, err)
	}
	return d, nil
}

func parseInt(raw string) (int, error) {
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid integer %q: %w", raw, err)
	}
	return n, nil
}
