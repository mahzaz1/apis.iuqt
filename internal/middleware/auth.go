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

		claims, err := tokens.ParseAccess(parts[1])
		if err != nil {
			utils.Error(w, http.StatusUnauthorized, "invalid or expired access token")
			return
		}

		userID, err := bson.ObjectIDFromHex(claims.UserID)
		if err != nil {
			utils.Error(w, http.StatusUnauthorized, "invalid access token subject")
			return
		}

		ctx := context.WithValue(r.Context(), userIDContextKey, userID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// UserIDFromContext returns the authenticated user ID.
func UserIDFromContext(ctx context.Context) (bson.ObjectID, bool) {
	userID, ok := ctx.Value(userIDContextKey).(bson.ObjectID)
	return userID, ok
}
