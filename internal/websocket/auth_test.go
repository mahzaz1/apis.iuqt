package websocket

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"apis.iuqt/internal/modules/auth/token"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func newTestTokenManager(t *testing.T) *token.Manager {
	t.Helper()
	return token.NewManager(token.Config{
		AccessSecret:  "test-access-secret-with-enough-length",
		RefreshSecret: "test-refresh-secret-with-enough-length",
		AccessTTL:     time.Hour,
		RefreshTTL:    24 * time.Hour,
	})
}

func TestAuthenticateRequestBearer(t *testing.T) {
	t.Parallel()

	tokens := newTestTokenManager(t)
	userID := bson.NewObjectID()
	pair, err := tokens.Issue(userID, "sg", bson.NewObjectID())
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/chat/ws", nil)
	req.Header.Set("Authorization", "Bearer "+pair.AccessToken)

	got, err := AuthenticateRequest(req, tokens)
	if err != nil {
		t.Fatalf("AuthenticateRequest: %v", err)
	}
	if got != userID {
		t.Fatalf("expected %s, got %s", userID.Hex(), got.Hex())
	}
}

func TestAuthenticateRequestQueryToken(t *testing.T) {
	t.Parallel()

	tokens := newTestTokenManager(t)
	userID := bson.NewObjectID()
	pair, err := tokens.Issue(userID, "sg", bson.NewObjectID())
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/chat/ws?token="+pair.AccessToken, nil)
	got, err := AuthenticateRequest(req, tokens)
	if err != nil {
		t.Fatalf("AuthenticateRequest: %v", err)
	}
	if got != userID {
		t.Fatalf("expected %s, got %s", userID.Hex(), got.Hex())
	}
}

func TestAuthenticateRequestRejectsMissingAndInvalid(t *testing.T) {
	t.Parallel()

	tokens := newTestTokenManager(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/chat/ws", nil)
	if _, err := AuthenticateRequest(req, tokens); err == nil {
		t.Fatal("expected missing token error")
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/chat/ws", nil)
	req.Header.Set("Authorization", "Bearer not-a-jwt")
	if _, err := AuthenticateRequest(req, tokens); err == nil {
		t.Fatal("expected invalid token error")
	}
}
