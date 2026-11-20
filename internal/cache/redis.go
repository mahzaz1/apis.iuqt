package cache

import "apis.iuqt/internal/config"

// Redis holds Redis connection settings for cache and presence.
// Connection wiring will be added in a later task.
type Redis struct {
	Addr string
}

// NewRedis prepares Redis connection settings from config.
// It does not open a network connection yet.
func NewRedis(cfg *config.Config) *Redis {
	return &Redis{
		Addr: cfg.RedisAddr,
	}
}
