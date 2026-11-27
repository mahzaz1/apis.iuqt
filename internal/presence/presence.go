// Package presence tracks distributed WebSocket connection presence in Redis.
// It does not deliver messages across instances; NATS (or similar) is required for that.
package presence

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	keyPrefix     = "iuqt:presence"
	defaultTTL    = 90 * time.Second
	opTimeout     = 2 * time.Second
)

// Connection holds one active WebSocket presence record.
type Connection struct {
	UserID           string    `json:"user_id"`
	ServerInstanceID string    `json:"server_instance_id"`
	ConnectionID     string    `json:"connection_id"`
	LastSeenAt       time.Time `json:"last_seen_at"`
}

// Tracker is the distributed presence API used by the WebSocket hub.
type Tracker interface {
	RegisterConnection(ctx context.Context, conn Connection) error
	RefreshConnection(ctx context.Context, userID, connectionID string) error
	RemoveConnection(ctx context.Context, userID, connectionID string) error
	IsOnline(ctx context.Context, userID string) (bool, error)
	GetConnections(ctx context.Context, userID string) ([]Connection, error)
}

// Service stores presence records in Redis with per-connection TTL.
type Service struct {
	rdb *redis.Client
	ttl time.Duration
}

// Config configures Redis presence.
type Config struct {
	TTL time.Duration
}

// New creates a Redis-backed presence service.
func New(rdb *redis.Client, cfg Config) *Service {
	ttl := cfg.TTL
	if ttl <= 0 {
		ttl = defaultTTL
	}
	return &Service{rdb: rdb, ttl: ttl}
}

// RegisterConnection adds a connection record and indexes it under the user.
func (s *Service) RegisterConnection(ctx context.Context, conn Connection) error {
	if s == nil || s.rdb == nil {
		return nil
	}
	if err := validateConnection(conn); err != nil {
		return err
	}
	conn.LastSeenAt = time.Now().UTC()
	payload, err := json.Marshal(conn)
	if err != nil {
		return fmt.Errorf("marshal presence: %w", err)
	}

	ctx, cancel := withTimeout(ctx)
	defer cancel()

	connKey := connectionKey(conn.UserID, conn.ConnectionID)
	ukey := userKey(conn.UserID)
	pipe := s.rdb.TxPipeline()
	pipe.Set(ctx, connKey, payload, s.ttl)
	pipe.SAdd(ctx, ukey, conn.ConnectionID)
	// Keep the user index alive at least as long as connection keys.
	pipe.Expire(ctx, ukey, s.ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("register presence: %w", err)
	}
	return nil
}

// RefreshConnection renews TTL and last_seen_at for an existing connection.
func (s *Service) RefreshConnection(ctx context.Context, userID, connectionID string) error {
	if s == nil || s.rdb == nil {
		return nil
	}
	if userID == "" || connectionID == "" {
		return fmt.Errorf("user_id and connection_id are required")
	}

	ctx, cancel := withTimeout(ctx)
	defer cancel()

	connKey := connectionKey(userID, connectionID)
	raw, err := s.rdb.Get(ctx, connKey).Bytes()
	if err == redis.Nil {
		// Connection may have expired; treat refresh as a soft no-op.
		return nil
	}
	if err != nil {
		return fmt.Errorf("get presence: %w", err)
	}

	var conn Connection
	if err := json.Unmarshal(raw, &conn); err != nil {
		return fmt.Errorf("decode presence: %w", err)
	}
	conn.LastSeenAt = time.Now().UTC()
	payload, err := json.Marshal(conn)
	if err != nil {
		return fmt.Errorf("marshal presence: %w", err)
	}

	ukey := userKey(userID)
	pipe := s.rdb.TxPipeline()
	pipe.Set(ctx, connKey, payload, s.ttl)
	pipe.SAdd(ctx, ukey, connectionID)
	pipe.Expire(ctx, ukey, s.ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("refresh presence: %w", err)
	}
	return nil
}

// RemoveConnection deletes only the specified connection presence record.
func (s *Service) RemoveConnection(ctx context.Context, userID, connectionID string) error {
	if s == nil || s.rdb == nil {
		return nil
	}
	if userID == "" || connectionID == "" {
		return fmt.Errorf("user_id and connection_id are required")
	}

	ctx, cancel := withTimeout(ctx)
	defer cancel()

	connKey := connectionKey(userID, connectionID)
	ukey := userKey(userID)
	pipe := s.rdb.TxPipeline()
	pipe.Del(ctx, connKey)
	pipe.SRem(ctx, ukey, connectionID)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("remove presence: %w", err)
	}
	// Drop empty index so offline users leave no Redis residue.
	n, err := s.rdb.SCard(ctx, ukey).Result()
	if err == nil && n == 0 {
		_ = s.rdb.Del(ctx, ukey).Err()
	}
	return nil
}

// IsOnline reports whether the user has at least one non-expired connection.
// Stale SET members whose TTL keys expired are pruned.
func (s *Service) IsOnline(ctx context.Context, userID string) (bool, error) {
	conns, err := s.GetConnections(ctx, userID)
	if err != nil {
		return false, err
	}
	return len(conns) > 0, nil
}

// GetConnections returns active connections for a user across server instances.
func (s *Service) GetConnections(ctx context.Context, userID string) ([]Connection, error) {
	if s == nil || s.rdb == nil {
		return nil, nil
	}
	if userID == "" {
		return nil, fmt.Errorf("user_id is required")
	}

	ctx, cancel := withTimeout(ctx)
	defer cancel()

	members, err := s.rdb.SMembers(ctx, userKey(userID)).Result()
	if err != nil {
		return nil, fmt.Errorf("list presence members: %w", err)
	}
	if len(members) == 0 {
		return []Connection{}, nil
	}

	out := make([]Connection, 0, len(members))
	stale := make([]string, 0)
	for _, connectionID := range members {
		raw, err := s.rdb.Get(ctx, connectionKey(userID, connectionID)).Bytes()
		if err == redis.Nil {
			stale = append(stale, connectionID)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("get presence connection: %w", err)
		}
		var conn Connection
		if err := json.Unmarshal(raw, &conn); err != nil {
			stale = append(stale, connectionID)
			continue
		}
		out = append(out, conn)
	}

	if len(stale) > 0 {
		_ = s.rdb.SRem(ctx, userKey(userID), staleArgs(stale)...).Err()
	}
	return out, nil
}

// Noop is a presence tracker that ignores all operations (Redis unavailable).
type Noop struct{}

func (Noop) RegisterConnection(context.Context, Connection) error { return nil }
func (Noop) RefreshConnection(context.Context, string, string) error {
	return nil
}
func (Noop) RemoveConnection(context.Context, string, string) error { return nil }
func (Noop) IsOnline(context.Context, string) (bool, error)         { return false, nil }
func (Noop) GetConnections(context.Context, string) ([]Connection, error) {
	return []Connection{}, nil
}

func validateConnection(conn Connection) error {
	if conn.UserID == "" || conn.ConnectionID == "" || conn.ServerInstanceID == "" {
		return fmt.Errorf("user_id, connection_id, and server_instance_id are required")
	}
	return nil
}

func connectionKey(userID, connectionID string) string {
	return fmt.Sprintf("%s:conn:%s:%s", keyPrefix, userID, connectionID)
}

func userKey(userID string) string {
	return fmt.Sprintf("%s:user:%s", keyPrefix, userID)
}

func withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(ctx, opTimeout)
}

func staleArgs(ids []string) []any {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return args
}
