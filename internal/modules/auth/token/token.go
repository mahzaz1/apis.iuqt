package token

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Config holds JWT signing secrets and lifetimes.
type Config struct {
	AccessSecret  string
	RefreshSecret string
	AccessTTL     time.Duration
	RefreshTTL    time.Duration
}

// Claims carried in access and refresh JWTs.
type Claims struct {
	UserID     string `json:"uid"`
	HomeRegion string `json:"home_region"`
	TokenType  string `json:"token_type"`
	// SessionID ties the JWT to a refresh session so login-elsewhere can invalidate access tokens.
	SessionID string `json:"sid,omitempty"`
	jwt.RegisteredClaims
}

const (
	TokenTypeAccess  = "access"
	TokenTypeRefresh = "refresh"
)

// Pair is the access and refresh tokens returned after successful login.
type Pair struct {
	AccessToken           string
	RefreshToken          string
	AccessTokenExpiresAt  time.Time
	RefreshTokenExpiresAt time.Time
	RefreshTokenHash      string
}

// Manager issues JWT access and refresh tokens.
type Manager struct {
	cfg Config
}

// NewManager creates a JWT token manager.
func NewManager(cfg Config) *Manager {
	return &Manager{cfg: cfg}
}

// Issue creates a signed access token and refresh token for the user, bound to sessionID.
func (m *Manager) Issue(userID bson.ObjectID, homeRegion string, sessionID bson.ObjectID) (*Pair, error) {
	if sessionID.IsZero() {
		return nil, fmt.Errorf("session id is required")
	}
	now := time.Now().UTC()
	accessExp := now.Add(m.cfg.AccessTTL)
	refreshExp := now.Add(m.cfg.RefreshTTL)
	sid := sessionID.Hex()

	accessToken, err := m.sign(userID.Hex(), homeRegion, sid, TokenTypeAccess, m.cfg.AccessSecret, now, accessExp)
	if err != nil {
		return nil, fmt.Errorf("sign access token: %w", err)
	}

	refreshToken, err := m.sign(userID.Hex(), homeRegion, sid, TokenTypeRefresh, m.cfg.RefreshSecret, now, refreshExp)
	if err != nil {
		return nil, fmt.Errorf("sign refresh token: %w", err)
	}

	return &Pair{
		AccessToken:           accessToken,
		RefreshToken:          refreshToken,
		AccessTokenExpiresAt:  accessExp,
		RefreshTokenExpiresAt: refreshExp,
		RefreshTokenHash:      HashToken(refreshToken),
	}, nil
}

func (m *Manager) sign(userID, homeRegion, sessionID, tokenType, secret string, issuedAt, expiresAt time.Time) (string, error) {
	jti, err := randomID()
	if err != nil {
		return "", err
	}

	claims := Claims{
		UserID:     userID,
		HomeRegion: homeRegion,
		TokenType:  tokenType,
		SessionID:  sessionID,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			ID:        jti,
			IssuedAt:  jwt.NewNumericDate(issuedAt),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

// ParseAccess validates an access JWT and returns its claims.
func (m *Manager) ParseAccess(tokenString string) (*Claims, error) {
	return m.parse(tokenString, m.cfg.AccessSecret, TokenTypeAccess, true)
}

// ParseRefresh validates a refresh JWT (signature, expiry, claims) and returns its claims.
func (m *Manager) ParseRefresh(tokenString string) (*Claims, error) {
	return m.parse(tokenString, m.cfg.RefreshSecret, TokenTypeRefresh, true)
}

// ParseRefreshUnverifiedExpiry validates refresh JWT signature and type but ignores expiry.
// Used for logout so an expired refresh token can still identify a session to revoke.
func (m *Manager) ParseRefreshUnverifiedExpiry(tokenString string) (*Claims, error) {
	return m.parse(tokenString, m.cfg.RefreshSecret, TokenTypeRefresh, false)
}

func (m *Manager) parse(tokenString, secret, expectedType string, requireValidExpiry bool) (*Claims, error) {
	claims := &Claims{}
	opts := []jwt.ParserOption{}
	if !requireValidExpiry {
		opts = append(opts, jwt.WithoutClaimsValidation())
	}

	parsed, err := jwt.NewParser(opts...).ParseWithClaims(tokenString, claims, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodHS256 {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return []byte(secret), nil
	})
	if err != nil || !parsed.Valid {
		return nil, fmt.Errorf("invalid token: %w", err)
	}
	if claims.TokenType != expectedType {
		return nil, fmt.Errorf("token is not a %s token", expectedType)
	}
	if claims.UserID == "" {
		return nil, fmt.Errorf("token missing user id")
	}
	return claims, nil
}

// HashToken returns a SHA-256 hex digest of a token for secure storage.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate token id: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
