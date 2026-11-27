package websocket

import (
	"fmt"
	"net/http"
	"strings"

	"apis.iuqt/internal/modules/auth/token"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// AuthenticateRequest resolves the authenticated user for a WebSocket upgrade.
// It accepts Authorization: Bearer <access_token> or ?token=<access_token>
// (query token matches the project's WSS access convention).
func AuthenticateRequest(r *http.Request, tokens *token.Manager) (bson.ObjectID, error) {
	if tokens == nil {
		return bson.ObjectID{}, fmt.Errorf("token manager is required")
	}

	raw, err := extractAccessToken(r)
	if err != nil {
		return bson.ObjectID{}, err
	}

	claims, err := tokens.ParseAccess(raw)
	if err != nil {
		return bson.ObjectID{}, fmt.Errorf("invalid or expired access token")
	}

	userID, err := bson.ObjectIDFromHex(claims.UserID)
	if err != nil {
		return bson.ObjectID{}, fmt.Errorf("invalid access token subject")
	}
	return userID, nil
}

func extractAccessToken(r *http.Request) (string, error) {
	header := r.Header.Get("Authorization")
	if header != "" {
		parts := strings.SplitN(header, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
			return "", fmt.Errorf("invalid authorization header")
		}
		return parts[1], nil
	}

	queryToken := strings.TrimSpace(r.URL.Query().Get("token"))
	if queryToken != "" {
		return queryToken, nil
	}

	return "", fmt.Errorf("missing access token")
}
