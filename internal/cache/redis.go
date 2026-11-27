package cache

import (
	"context"
	"fmt"
	"time"

	"apis.iuqt/internal/config"

	"github.com/redis/go-redis/v9"
)

// Redis wraps a go-redis client used for cache and distributed presence.
type Redis struct {
	Addr   string
	Client *redis.Client
}

// Connect opens a Redis client from config and verifies it with Ping.
// Returns a disconnected handle with Client=nil when Redis is optional and unreachable
// is not desired — callers should treat Connect errors as fatal when Redis is required.
func Connect(ctx context.Context, cfg *config.Config) (*Redis, error) {
	if cfg == nil {
		return nil, fmt.Errorf("config is required")
	}
	addr := cfg.RedisAddr
	if addr == "" {
		return nil, fmt.Errorf("REDIS_ADDR is required")
	}

	client := redis.NewClient(&redis.Options{
		Addr:         addr,
		DialTimeout:  3 * time.Second,
		ReadTimeout:  2 * time.Second,
		WriteTimeout: 2 * time.Second,
	})

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := client.Ping(pingCtx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("redis ping: %w", err)
	}

	return &Redis{
		Addr:   addr,
		Client: client,
	}, nil
}

// Close closes the Redis client.
func (r *Redis) Close() error {
	if r == nil || r.Client == nil {
		return nil
	}
	if err := r.Client.Close(); err != nil {
		return fmt.Errorf("redis close: %w", err)
	}
	return nil
}
