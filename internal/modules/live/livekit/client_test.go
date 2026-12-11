package livekit

import (
	"strings"
	"testing"
	"time"

	"github.com/livekit/protocol/auth"
	lkproto "github.com/livekit/protocol/livekit"
)

func TestMintToken(t *testing.T) {
	t.Parallel()
	secret := "secretsecretsecretsecretsecret12"
	client, err := New(Config{
		URL:       "wss://example.livekit.cloud",
		APIKey:    "devkey",
		APISecret: secret,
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

	verifier, err := auth.ParseAPIToken(token)
	if err != nil {
		t.Fatalf("parse token: %v", err)
	}
	_, grants, err := verifier.Verify(secret)
	if err != nil {
		t.Fatalf("verify token: %v", err)
	}
	if grants == nil || grants.RoomConfig == nil {
		t.Fatal("expected room config for low-latency playout")
	}
	rc := (*lkproto.RoomConfiguration)(grants.RoomConfig)
	if rc.GetMinPlayoutDelay() != callMinPlayoutDelayMs || rc.GetMaxPlayoutDelay() != callMaxPlayoutDelayMs {
		t.Fatalf("playout delay = %d/%d, want %d/%d",
			rc.GetMinPlayoutDelay(), rc.GetMaxPlayoutDelay(), callMinPlayoutDelayMs, callMaxPlayoutDelayMs)
	}
	if rc.GetSyncStreams() {
		t.Fatal("sync_streams must stay false for low-latency calls")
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
