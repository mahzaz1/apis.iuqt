package notify

import (
	"context"
	"log"
	"math"
	"math/rand"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// UnreadCounter loads conversation unread counts (Mongo is source of truth).
type UnreadCounter interface {
	CountUnreadInConversation(ctx context.Context, userID bson.ObjectID, conversationID string) (int64, error)
}

// ViewingChecker reports whether tray push should still be sent for a chat.
// Prefer Hub.ShouldPushMessage: false means user is viewing the conversation.
type ViewingChecker interface {
	ShouldPushMessage(userID bson.ObjectID, conversationID string) bool
}

// ClearNotifier asks clients to dismiss already-displayed tray notifications.
// The OS is never cleared by the server; Flutter must cancel local notifications.
type ClearNotifier interface {
	NotifyNotificationClear(userID bson.ObjectID, conversationID, reason string, unreadCount int64)
}

// ChatQueueConfig tunes debounce, worker polling, and retries.
type ChatQueueConfig struct {
	Debounce      time.Duration
	PollInterval  time.Duration
	LeaseTTL      time.Duration
	MaxAttempts   int
	ClaimLimit    int64
	WorkerID      string
	BatchTimeout  time.Duration
}

// DefaultChatQueueConfig returns production defaults.
func DefaultChatQueueConfig() ChatQueueConfig {
	return ChatQueueConfig{
		Debounce:     2 * time.Second,
		PollInterval: 500 * time.Millisecond,
		LeaseTTL:     30 * time.Second,
		MaxAttempts:  8,
		ClaimLimit:   32,
		BatchTimeout: 20 * time.Second,
	}
}

// QueueMetrics is process-local observability for the chat notify worker.
type QueueMetrics struct {
	JobsCreated              atomic.Int64
	JobsAggregated           atomic.Int64
	NotificationsSent        atomic.Int64
	NotificationsSkipped     atomic.Int64
	Retries                  atomic.Int64
	PermanentFails           atomic.Int64
	InvalidTokens            atomic.Int64 // reserved; token drops logged by FirebasePush
	ProcessTicks             atomic.Int64
	ProcessLatencySumMs      atomic.Int64
	LastProcessLatencyMs     atomic.Int64
	LastTickAtUnix           atomic.Int64
	ClaimErrors              atomic.Int64
	StoreErrors              atomic.Int64
}

// HealthSnapshot is a safe, non-sensitive queue health payload.
type HealthSnapshot struct {
	WorkerID             string           `json:"worker_id"`
	Debounce             string           `json:"debounce"`
	PollInterval         string           `json:"poll_interval"`
	MaxAttempts          int              `json:"max_attempts"`
	JobsCreated          int64            `json:"jobs_created"`
	JobsAggregated       int64            `json:"jobs_aggregated"`
	NotificationsSent    int64            `json:"notifications_sent"`
	NotificationsSkipped int64            `json:"notifications_skipped"`
	Retries              int64            `json:"retries"`
	PermanentFails       int64            `json:"permanent_fails"`
	ClaimErrors          int64            `json:"claim_errors"`
	StoreErrors          int64            `json:"store_errors"`
	ProcessTicks         int64            `json:"process_ticks"`
	LastProcessLatencyMs int64            `json:"last_process_latency_ms"`
	AvgProcessLatencyMs  int64            `json:"avg_process_latency_ms"`
	LastTickAt           string           `json:"last_tick_at,omitempty"`
	BacklogActive        int64            `json:"backlog_active"`
	StatusCounts         map[string]int64 `json:"status_counts,omitempty"`
}

// ChatNotifyQueue aggregates chat pushes and processes them with durable leases.
type ChatNotifyQueue struct {
	store   PendingStore
	push    PushSender
	unread  UnreadCounter
	viewing ViewingChecker
	clearer ClearNotifier
	cfg     ChatQueueConfig
	Metrics QueueMetrics
}

// NewChatNotifyQueue builds a queue. push/store are required for Start.
func NewChatNotifyQueue(store PendingStore, push PushSender, unread UnreadCounter, viewing ViewingChecker, cfg ChatQueueConfig) *ChatNotifyQueue {
	def := DefaultChatQueueConfig()
	if cfg.Debounce <= 0 {
		cfg.Debounce = def.Debounce
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = def.PollInterval
	}
	if cfg.LeaseTTL <= 0 {
		cfg.LeaseTTL = def.LeaseTTL
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = def.MaxAttempts
	}
	if cfg.ClaimLimit <= 0 {
		cfg.ClaimLimit = def.ClaimLimit
	}
	if cfg.BatchTimeout <= 0 {
		cfg.BatchTimeout = def.BatchTimeout
	}
	if strings.TrimSpace(cfg.WorkerID) == "" {
		cfg.WorkerID = uuid.NewString()
	}
	return &ChatNotifyQueue{
		store:   store,
		push:    push,
		unread:  unread,
		viewing: viewing,
		cfg:     cfg,
	}
}

// SetClearNotifier registers multi-device tray clear fan-out (notification.clear).
func (q *ChatNotifyQueue) SetClearNotifier(clearer ClearNotifier) {
	if q == nil {
		return
	}
	q.clearer = clearer
}

// EnqueueMessage schedules or aggregates a chat notification for the recipient.
func (q *ChatNotifyQueue) EnqueueMessage(ctx context.Context, in ChatEnqueueInput) {
	if q == nil || q.store == nil {
		return
	}
	created, err := q.store.Enqueue(ctx, in, q.cfg.Debounce)
	if err != nil {
		q.Metrics.StoreErrors.Add(1)
		log.Printf("push_queue enqueue error user=%s conv=%s msg=%s: %v",
			in.UserID.Hex(), in.ConversationID, in.LatestMessageID, err)
		return
	}
	if created {
		q.Metrics.JobsCreated.Add(1)
		log.Printf("push_queue job_created user=%s conv=%s msg=%s",
			in.UserID.Hex(), in.ConversationID, in.LatestMessageID)
		return
	}
	q.Metrics.JobsAggregated.Add(1)
	log.Printf("push_queue job_aggregated user=%s conv=%s msg=%s",
		in.UserID.Hex(), in.ConversationID, in.LatestMessageID)
}

// CancelConversation drops pending/leased jobs when the user reads or opens the chat.
func (q *ChatNotifyQueue) CancelConversation(ctx context.Context, userID bson.ObjectID, conversationID string) {
	if q == nil || q.store == nil || userID.IsZero() || conversationID == "" {
		return
	}
	n, err := q.store.CancelConversation(ctx, userID, conversationID)
	if err != nil {
		q.Metrics.StoreErrors.Add(1)
		log.Printf("push_queue cancel error user=%s conv=%s: %v", userID.Hex(), conversationID, err)
		return
	}
	if n > 0 {
		q.Metrics.NotificationsSkipped.Add(n)
		log.Printf("push_queue job_cancelled user=%s conv=%s count=%d", userID.Hex(), conversationID, n)
	}
}

// Health returns a safe operational snapshot (no message previews or credentials).
func (q *ChatNotifyQueue) Health(ctx context.Context) HealthSnapshot {
	snap := HealthSnapshot{
		WorkerID:             q.cfg.WorkerID,
		Debounce:             q.cfg.Debounce.String(),
		PollInterval:         q.cfg.PollInterval.String(),
		MaxAttempts:          q.cfg.MaxAttempts,
		JobsCreated:          q.Metrics.JobsCreated.Load(),
		JobsAggregated:       q.Metrics.JobsAggregated.Load(),
		NotificationsSent:    q.Metrics.NotificationsSent.Load(),
		NotificationsSkipped: q.Metrics.NotificationsSkipped.Load(),
		Retries:              q.Metrics.Retries.Load(),
		PermanentFails:       q.Metrics.PermanentFails.Load(),
		ClaimErrors:          q.Metrics.ClaimErrors.Load(),
		StoreErrors:          q.Metrics.StoreErrors.Load(),
		ProcessTicks:         q.Metrics.ProcessTicks.Load(),
		LastProcessLatencyMs: q.Metrics.LastProcessLatencyMs.Load(),
	}
	if ticks := snap.ProcessTicks; ticks > 0 {
		snap.AvgProcessLatencyMs = q.Metrics.ProcessLatencySumMs.Load() / ticks
	}
	if ts := q.Metrics.LastTickAtUnix.Load(); ts > 0 {
		snap.LastTickAt = time.Unix(ts, 0).UTC().Format(time.RFC3339)
	}
	if q.store != nil {
		if n, err := q.store.CountActive(ctx); err == nil {
			snap.BacklogActive = n
		} else {
			q.Metrics.StoreErrors.Add(1)
		}
		if counts, err := q.store.CountByStatus(ctx); err == nil {
			snap.StatusCounts = counts
		}
	}
	return snap
}

// Start runs the claim/process loop until ctx is cancelled (graceful shutdown).
func (q *ChatNotifyQueue) Start(ctx context.Context) {
	if q == nil || q.store == nil || q.push == nil {
		return
	}
	log.Printf("push_queue worker_start id=%s debounce=%s poll=%s max_attempts=%d",
		q.cfg.WorkerID, q.cfg.Debounce, q.cfg.PollInterval, q.cfg.MaxAttempts)
	ticker := time.NewTicker(q.cfg.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Printf("push_queue worker_stop id=%s", q.cfg.WorkerID)
			return
		case <-ticker.C:
			q.tick(ctx)
		}
	}
}

func (q *ChatNotifyQueue) tick(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, q.cfg.BatchTimeout)
	defer cancel()
	jobs, err := q.store.ClaimDue(ctx, q.cfg.WorkerID, q.cfg.LeaseTTL, q.cfg.ClaimLimit)
	if err != nil {
		q.Metrics.ClaimErrors.Add(1)
		log.Printf("push_queue claim error: %v", err)
		return
	}
	started := time.Now()
	for i := range jobs {
		q.processOne(ctx, &jobs[i])
	}
	latency := time.Since(started).Milliseconds()
	q.Metrics.ProcessTicks.Add(1)
	q.Metrics.ProcessLatencySumMs.Add(latency)
	q.Metrics.LastProcessLatencyMs.Store(latency)
	q.Metrics.LastTickAtUnix.Store(time.Now().Unix())
	if len(jobs) > 0 {
		backlog, _ := q.store.CountActive(ctx)
		log.Printf("push_queue tick processed=%d backlog=%d latency_ms=%d",
			len(jobs), backlog, latency)
	}
}

func (q *ChatNotifyQueue) processOne(ctx context.Context, job *PendingJob) {
	if job == nil {
		return
	}
	// Re-check cancel / viewing / unread before send.
	fresh, err := q.store.Refresh(ctx, job.ID)
	if err != nil {
		log.Printf("push_queue refresh error id=%s: %v", job.ID.Hex(), err)
		q.retryOrFail(ctx, job, err)
		return
	}
	if fresh == nil || fresh.Status == JobStatusCancelled {
		q.Metrics.NotificationsSkipped.Add(1)
		return
	}
	if fresh.Status != JobStatusLeased || fresh.LeaseOwner != q.cfg.WorkerID {
		return
	}
	if fresh.Dirty {
		ok, err := q.store.RequeueDirty(ctx, fresh.ID, q.cfg.WorkerID, q.cfg.Debounce)
		if err != nil {
			log.Printf("push_queue requeue_dirty error id=%s: %v", fresh.ID.Hex(), err)
		} else if ok {
			q.Metrics.JobsAggregated.Add(1)
			log.Printf("push_queue requeue_dirty id=%s conv=%s", fresh.ID.Hex(), fresh.ConversationID)
		}
		return
	}

	if q.viewing != nil && !q.viewing.ShouldPushMessage(fresh.UserID, fresh.ConversationID) {
		q.markSkipped(ctx, fresh, "viewing")
		return
	}

	var unread int64
	if q.unread != nil {
		unread, err = q.unread.CountUnreadInConversation(ctx, fresh.UserID, fresh.ConversationID)
		if err != nil {
			log.Printf("push_queue unread error user=%s conv=%s: %v",
				fresh.UserID.Hex(), fresh.ConversationID, err)
			q.retryOrFail(ctx, fresh, err)
			return
		}
		if unread <= 0 {
			q.markSkipped(ctx, fresh, "unread_zero")
			return
		}
	}

	payload := PushPayload{
		Type:           TypeNewMessage,
		ConversationID: fresh.ConversationID,
		MessageID:      fresh.LatestMessageID,
		MessageType:    fresh.MessageType,
		Preview:        fresh.Preview,
		SenderID:       fresh.SenderID,
		SenderName:     fresh.SenderName,
		GroupName:      fresh.GroupName,
		UserID:         fresh.UserID.Hex(),
		UnreadCount:    unread,
	}

	sendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	err = q.push.SendToUsers(sendCtx, []bson.ObjectID{fresh.UserID}, payload)
	cancel()
	if err != nil {
		log.Printf("push_queue send error user=%s conv=%s attempt=%d: %v",
			fresh.UserID.Hex(), fresh.ConversationID, fresh.Attempt+1, err)
		q.retryOrFail(ctx, fresh, err)
		return
	}

	// If dirty arrived during send, requeue instead of terminal sent.
	again, _ := q.store.Refresh(ctx, fresh.ID)
	if again != nil && again.Dirty && again.LeaseOwner == q.cfg.WorkerID {
		ok, _ := q.store.RequeueDirty(ctx, fresh.ID, q.cfg.WorkerID, q.cfg.Debounce)
		if ok {
			q.Metrics.JobsAggregated.Add(1)
			q.Metrics.NotificationsSent.Add(1) // first send already went out; collapse_key covers dup
			log.Printf("push_queue sent_then_requeue id=%s conv=%s msg=%s unread=%d",
				fresh.ID.Hex(), fresh.ConversationID, fresh.LatestMessageID, unread)
			return
		}
	}

	ok, err := q.store.CompleteSent(ctx, fresh.ID, q.cfg.WorkerID)
	if err != nil {
		log.Printf("push_queue complete error id=%s: %v", fresh.ID.Hex(), err)
		return
	}
	if ok {
		q.Metrics.NotificationsSent.Add(1)
		log.Printf("push_queue sent user=%s conv=%s msg=%s unread=%d",
			fresh.UserID.Hex(), fresh.ConversationID, fresh.LatestMessageID, unread)
	}
}

func (q *ChatNotifyQueue) markSkipped(ctx context.Context, job *PendingJob, reason string) {
	q.Metrics.NotificationsSkipped.Add(1)
	log.Printf("push_queue skipped reason=%s user=%s conv=%s", reason, job.UserID.Hex(), job.ConversationID)
	if _, err := q.store.CancelConversation(ctx, job.UserID, job.ConversationID); err != nil {
		q.Metrics.StoreErrors.Add(1)
		log.Printf("push_queue skip_cancel error id=%s: %v", job.ID.Hex(), err)
	}
	if q.clearer != nil {
		unread := int64(-1)
		if reason == "unread_zero" {
			unread = 0
		}
		q.clearer.NotifyNotificationClear(job.UserID, job.ConversationID, reason, unread)
	}
}

func (q *ChatNotifyQueue) retryOrFail(ctx context.Context, job *PendingJob, cause error) {
	attempt := job.Attempt + 1
	if attempt >= q.cfg.MaxAttempts {
		q.Metrics.PermanentFails.Add(1)
		msg := ""
		if cause != nil {
			msg = cause.Error()
		}
		_, _ = q.store.MarkFailed(ctx, job.ID, q.cfg.WorkerID, msg)
		log.Printf("push_queue permanent_fail id=%s attempt=%d err=%v", job.ID.Hex(), attempt, cause)
		return
	}
	q.Metrics.Retries.Add(1)
	next := time.Now().UTC().Add(backoffWithJitter(attempt))
	msg := ""
	if cause != nil {
		msg = cause.Error()
	}
	_, _ = q.store.ScheduleRetry(ctx, job.ID, q.cfg.WorkerID, attempt, next, msg)
	log.Printf("push_queue retry id=%s attempt=%d next_run_at=%s", job.ID.Hex(), attempt, next.Format(time.RFC3339))
}

func backoffWithJitter(attempt int) time.Duration {
	// 1s, 2s, 4s, ... capped at 5m, plus 0–20% jitter.
	exp := math.Min(float64(attempt-1), 8)
	base := time.Duration(math.Pow(2, exp)) * time.Second
	if base > 5*time.Minute {
		base = 5 * time.Minute
	}
	if base < time.Second {
		base = time.Second
	}
	jitter := time.Duration(rand.Int63n(int64(base)/5 + 1))
	return base + jitter
}

// FormatUnread puts unread into push data maps.
func FormatUnread(n int64) string {
	if n <= 0 {
		return ""
	}
	return strconv.FormatInt(n, 10)
}
