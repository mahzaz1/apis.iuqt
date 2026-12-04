package livekit

import (
	"strings"
	"testing"
	"time"
)

func TestMintToken(t *testing.T) {
	t.Parallel()
	client, err := New(Config{
		URL:       "wss://example.livekit.cloud",
		APIKey:    "devkey",
		APISecret: "secretsecretsecretsecretsecret12",
		TokenTTL:  time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	token, err := client.MintToken(TokenParams{
		Identity:   "user1",
		Name:       "User One",
		RoomName:   "call_abc",
		CanPublish: true,
		CanVideo:   false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if token == "" || strings.Count(token, ".") != 2 {
		t.Fatalf("expected JWT, got %q", token)
	}
}

func TestNewRequiresCredentials(t *testing.T) {
	t.Parallel()
	if _, err := New(Config{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestRoomNames(t *testing.T) {
	t.Parallel()
	if PrivateRoomName("abc") != "call_abc" {
		t.Fatal("private room")
	}
	if GroupRoomName("abc") != "gcall_abc" {
		t.Fatal("group room")
	}
}
