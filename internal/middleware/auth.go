package middleware

import (
	"context"
	"net/http"
	"strings"

	"apis.iuqt/internal/modules/auth/token"
	"apis.iuqt/pkg/utils"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type contextKey string

const userIDContextKey contextKey = "auth_user_id"

// SessionActiveFunc reports whether a JWT-bound session is still valid.
type SessionActiveFunc func(ctx context.Context, sessionID, userID bson.ObjectID) (bool, error)

var checkSession SessionActiveFunc

// SetSessionChecker enables single-session enforcement for access JWTs.
// When set, access tokens must carry a live (non-revoked, non-expired) session id.
func SetSessionChecker(fn SessionActiveFunc) {
	checkSession = fn
}

// RequireAccess authenticates requests using a Bearer access JWT.
func RequireAccess(tokens *token.Manager, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		if header == "" {
			utils.Error(w, http.StatusUnauthorized, "missing authorization header")
			return
		}
		parts := strings.SplitN(header, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
			utils.Error(w, http.StatusUnauthorized, "invalid authorization header")
			return
		}

		userID, err := AuthenticateAccessToken(r.Context(), tokens, parts[1])
		if err != nil {
			utils.Error(w, http.StatusUnauthorized, err.Error())
			return
		}

		ctx := context.WithValue(r.Context(), userIDContextKey, userID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// AuthenticateAccessToken validates an access JWT and, when configured, its session binding.
func AuthenticateAccessToken(ctx context.Context, tokens *token.Manager, raw string) (bson.ObjectID, error) {
	claims, err := tokens.ParseAccess(raw)
	if err != nil {
		return bson.ObjectID{}, errInvalidAccess
	}

	userID, err := bson.ObjectIDFromHex(claims.UserID)
	if err != nil {
		return bson.ObjectID{}, errInvalidSubject
	}

	if checkSession != nil {
		if claims.SessionID == "" {
			return bson.ObjectID{}, errSessionReplaced
		}
		sessionID, err := bson.ObjectIDFromHex(claims.SessionID)
		if err != nil {
			return bson.ObjectID{}, errSessionReplaced
		}
		active, err := checkSession(ctx, sessionID, userID)
		if err != nil {
			return bson.ObjectID{}, errInvalidAccess
		}
		if !active {
			return bson.ObjectID{}, errSessionReplaced
		}
	}

	return userID, nil
}

var (
	errInvalidAccess   = errString("invalid or expired access token")
	errInvalidSubject  = errString("invalid access token subject")
	errSessionReplaced = errString("session replaced")
)

type errString string

func (e errString) Error() string { return string(e) }

// UserIDFromContext returns the authenticated user ID.
func UserIDFromContext(ctx context.Context) (bson.ObjectID, bool) {
	userID, ok := ctx.Value(userIDContextKey).(bson.ObjectID)
	return userID, ok
}
