// Package livekit wraps the LiveKit server SDK for room and token operations.
package livekit

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/webhook"
	lksdk "github.com/livekit/server-sdk-go/v2"
)

// Config holds LiveKit Cloud credentials.
type Config struct {
	URL       string
	APIKey    string
	APISecret string
	TokenTTL  time.Duration
}

// TokenParams describes a participant access token.
type TokenParams struct {
	Identity   string
	Name       string
	RoomName   string
	CanPublish bool
	CanVideo   bool
	TTL        time.Duration
}

// Client talks to LiveKit Cloud.
type Client struct {
	cfg        Config
	roomClient *lksdk.RoomServiceClient
	provider   *auth.SimpleKeyProvider
}

// New creates a LiveKit client. Returns an error when credentials are incomplete.
func New(cfg Config) (*Client, error) {
	if cfg.URL == "" || cfg.APIKey == "" || cfg.APISecret == "" {
		return nil, fmt.Errorf("livekit url, api key, and api secret are required")
	}
	if cfg.TokenTTL <= 0 {
		cfg.TokenTTL = time.Hour
	}
	return &Client{
		cfg:        cfg,
		roomClient: lksdk.NewRoomServiceClient(cfg.URL, cfg.APIKey, cfg.APISecret),
		provider:   auth.NewSimpleKeyProvider(cfg.APIKey, cfg.APISecret),
	}, nil
}

// URL returns the LiveKit WebSocket URL for clients.
func (c *Client) URL() string {
	if c == nil {
		return ""
	}
	return c.cfg.URL
}

// Interactive call playout delay (ms). Explicit low max turns on LiveKit's
// playout-delay path so subscribers don't fall back to large platform jitter
// buffers (often 200–400ms+), which Flutter reports as heavy video lag.
const (
	callMinPlayoutDelayMs = uint32(0)
	callMaxPlayoutDelayMs = uint32(50) // keep under ~0.1s for conversational A/V
)

// CreateRoom ensures a LiveKit room exists with low-latency media settings.
func (c *Client) CreateRoom(ctx context.Context, roomName string) error {
	if c == nil || c.roomClient == nil {
		return fmt.Errorf("livekit client is not configured")
	}
	_, err := c.roomClient.CreateRoom(ctx, &livekit.CreateRoomRequest{
		Name:             roomName,
		EmptyTimeout:     60 * 5,
		DepartureTimeout: 20,
		MinPlayoutDelay:  callMinPlayoutDelayMs,
		MaxPlayoutDelay:  callMaxPlayoutDelayMs,
		// SyncStreams adds latency when used with larger playout windows; keep off.
		SyncStreams: false,
	})
	if err != nil {
		return fmt.Errorf("create livekit room: %w", err)
	}
	return nil
}

// DeleteRoom removes a LiveKit room (best-effort cleanup).
func (c *Client) DeleteRoom(ctx context.Context, roomName string) error {
	if c == nil || c.roomClient == nil {
		return fmt.Errorf("livekit client is not configured")
	}
	_, err := c.roomClient.DeleteRoom(ctx, &livekit.DeleteRoomRequest{Room: roomName})
	if err != nil {
		return fmt.Errorf("delete livekit room: %w", err)
	}
	return nil
}

// RemoveParticipant disconnects a participant from the room.
func (c *Client) RemoveParticipant(ctx context.Context, roomName, identity string) error {
	if c == nil || c.roomClient == nil {
		return fmt.Errorf("livekit client is not configured")
	}
	_, err := c.roomClient.RemoveParticipant(ctx, &livekit.RoomParticipantIdentity{
		Room:     roomName,
		Identity: identity,
	})
	if err != nil {
		return fmt.Errorf("remove livekit participant: %w", err)
	}
	return nil
}

// MintToken creates a short-lived, room-scoped participant JWT.
func (c *Client) MintToken(params TokenParams) (string, error) {
	if c == nil {
		return "", fmt.Errorf("livekit client is not configured")
	}
	if params.Identity == "" || params.RoomName == "" {
		return "", fmt.Errorf("identity and room name are required")
	}
	ttl := params.TTL
	if ttl <= 0 {
		ttl = c.cfg.TokenTTL
	}
	at := auth.NewAccessToken(c.cfg.APIKey, c.cfg.APISecret)
	grant := &auth.VideoGrant{
		RoomJoin:     true,
		Room:         params.RoomName,
		CanPublish:   boolPtr(params.CanPublish),
		CanSubscribe: boolPtr(true),
	}
	if params.CanPublish && !params.CanVideo {
		// Voice-only: allow microphone (and screenshare data if needed later).
		grant.CanPublishSources = []string{"microphone"}
	}
	// RoomConfiguration applies only when the room is first created via join.
	// CreateRoom already sets the same delays; this keeps auto-create paths consistent.
	at.SetVideoGrant(grant).
		SetIdentity(params.Identity).
		SetName(params.Name).
		SetValidFor(ttl).
		SetRoomConfig(&livekit.RoomConfiguration{
			Name:             params.RoomName,
			EmptyTimeout:     60 * 5,
			DepartureTimeout: 20,
			MinPlayoutDelay:  callMinPlayoutDelayMs,
			MaxPlayoutDelay:  callMaxPlayoutDelayMs,
			SyncStreams:      false,
		})
	token, err := at.ToJWT()
	if err != nil {
		return "", fmt.Errorf("mint livekit token: %w", err)
	}
	return token, nil
}

// ReceiveWebhook verifies and parses a LiveKit webhook HTTP request.
func (c *Client) ReceiveWebhook(r *http.Request) (*livekit.WebhookEvent, error) {
	if c == nil || c.provider == nil {
		return nil, fmt.Errorf("livekit client is not configured")
	}
	event, err := webhook.ReceiveWebhookEvent(r, c.provider)
	if err != nil {
		return nil, fmt.Errorf("verify livekit webhook: %w", err)
	}
	return event, nil
}

func boolPtr(v bool) *bool { return &v }

// PrivateRoomName builds a private call room name.
func PrivateRoomName(callIDHex string) string { return "call_" + callIDHex }

// GroupRoomName builds a group call room name.
func GroupRoomName(callIDHex string) string { return "gcall_" + callIDHex }
