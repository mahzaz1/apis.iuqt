package presence

import (
	"context"
	"fmt"

	"github.com/redis/go-redis/v9"
)

// ViewingTracker stores which conversation a WebSocket connection is actively viewing.
// Used so every API replica can suppress tray push for that chat.
type ViewingTracker interface {
	SetViewing(ctx context.Context, userID, connectionID, conversationID string) error
	ClearViewing(ctx context.Context, userID, connectionID string) error
	RefreshViewing(ctx context.Context, userID, connectionID string) error
	IsViewingConversation(ctx context.Context, userID, conversationID string) (bool, error)
}

// Ensure Service implements ViewingTracker.
var _ ViewingTracker = (*Service)(nil)

// SetViewing records that connectionID is foreground-viewing conversationID.
// Replaces any previous conversation for that connection.
func (s *Service) SetViewing(ctx context.Context, userID, connectionID, conversationID string) error {
	if s == nil || s.rdb == nil {
		return nil
	}
	if userID == "" || connectionID == "" || conversationID == "" {
		return fmt.Errorf("user_id, connection_id, and conversation_id are required")
	}
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	connKey := viewingConnKey(userID, connectionID)
	prev, err := s.rdb.Get(ctx, connKey).Result()
	if err != nil && err != redis.Nil {
		return fmt.Errorf("get viewing: %w", err)
	}

	pipe := s.rdb.TxPipeline()
	if prev != "" && prev != conversationID {
		pipe.SRem(ctx, viewingConvKey(userID, prev), connectionID)
	}
	pipe.Set(ctx, connKey, conversationID, s.ttl)
	pipe.SAdd(ctx, viewingConvKey(userID, conversationID), connectionID)
	pipe.Expire(ctx, viewingConvKey(userID, conversationID), s.ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("set viewing: %w", err)
	}
	return nil
}

// ClearViewing removes viewing state for a connection (background, leave chat, disconnect).
func (s *Service) ClearViewing(ctx context.Context, userID, connectionID string) error {
	if s == nil || s.rdb == nil {
		return nil
	}
	if userID == "" || connectionID == "" {
		return fmt.Errorf("user_id and connection_id are required")
	}
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	connKey := viewingConnKey(userID, connectionID)
	prev, err := s.rdb.Get(ctx, connKey).Result()
	if err == redis.Nil {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get viewing: %w", err)
	}

	pipe := s.rdb.TxPipeline()
	pipe.Del(ctx, connKey)
	if prev != "" {
		ckey := viewingConvKey(userID, prev)
		pipe.SRem(ctx, ckey, connectionID)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("clear viewing: %w", err)
	}
	if prev != "" {
		ckey := viewingConvKey(userID, prev)
		n, err := s.rdb.SCard(ctx, ckey).Result()
		if err == nil && n == 0 {
			_ = s.rdb.Del(ctx, ckey).Err()
		}
	}
	return nil
}

// RefreshViewing renews TTL for an existing viewing record (heartbeat).
func (s *Service) RefreshViewing(ctx context.Context, userID, connectionID string) error {
	if s == nil || s.rdb == nil {
		return nil
	}
	if userID == "" || connectionID == "" {
		return fmt.Errorf("user_id and connection_id are required")
	}
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	connKey := viewingConnKey(userID, connectionID)
	conv, err := s.rdb.Get(ctx, connKey).Result()
	if err == redis.Nil {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get viewing: %w", err)
	}
	pipe := s.rdb.TxPipeline()
	pipe.Expire(ctx, connKey, s.ttl)
	if conv != "" {
		ckey := viewingConvKey(userID, conv)
		pipe.SAdd(ctx, ckey, connectionID) // ensure membership
		pipe.Expire(ctx, ckey, s.ttl)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("refresh viewing: %w", err)
	}
	return nil
}

// IsViewingConversation reports whether any connection for the user is viewing the chat.
func (s *Service) IsViewingConversation(ctx context.Context, userID, conversationID string) (bool, error) {
	if s == nil || s.rdb == nil {
		return false, nil
	}
	if userID == "" || conversationID == "" {
		return false, fmt.Errorf("user_id and conversation_id are required")
	}
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	ckey := viewingConvKey(userID, conversationID)
	members, err := s.rdb.SMembers(ctx, ckey).Result()
	if err != nil {
		return false, fmt.Errorf("list viewing members: %w", err)
	}
	if len(members) == 0 {
		return false, nil
	}

	stale := make([]string, 0)
	active := false
	for _, connectionID := range members {
		got, err := s.rdb.Get(ctx, viewingConnKey(userID, connectionID)).Result()
		if err == redis.Nil {
			stale = append(stale, connectionID)
			continue
		}
		if err != nil {
			return false, fmt.Errorf("get viewing connection: %w", err)
		}
		if got == conversationID {
			active = true
		} else {
			stale = append(stale, connectionID)
		}
	}
	if len(stale) > 0 {
		_ = s.rdb.SRem(ctx, ckey, staleArgs(stale)...).Err()
	}
	return active, nil
}

// NoopViewing ignores viewing operations (Redis unavailable).
type NoopViewing struct{}

func (NoopViewing) SetViewing(context.Context, string, string, string) error { return nil }
func (NoopViewing) ClearViewing(context.Context, string, string) error       { return nil }
func (NoopViewing) RefreshViewing(context.Context, string, string) error     { return nil }
func (NoopViewing) IsViewingConversation(context.Context, string, string) (bool, error) {
	return false, nil
}

func viewingConnKey(userID, connectionID string) string {
	return fmt.Sprintf("%s:viewing:conn:%s:%s", keyPrefix, userID, connectionID)
}

func viewingConvKey(userID, conversationID string) string {
	return fmt.Sprintf("%s:viewing:conv:%s:%s", keyPrefix, userID, conversationID)
}
