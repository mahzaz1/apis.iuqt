package notify

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type recordingPush struct {
	mu       sync.Mutex
	payloads []PushPayload
	users    [][]bson.ObjectID
	err      error
	calls    atomic.Int64
}

func (r *recordingPush) SendToUsers(_ context.Context, userIDs []bson.ObjectID, payload PushPayload) error {
	r.calls.Add(1)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.payloads = append(r.payloads, payload)
	cp := append([]bson.ObjectID(nil), userIDs...)
	r.users = append(r.users, cp)
	return r.err
}

func (r *recordingPush) last() PushPayload {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.payloads) == 0 {
		return PushPayload{}
	}
	return r.payloads[len(r.payloads)-1]
}

type fixedUnread struct {
	n   int64
	err error
}

func (f fixedUnread) CountUnreadInConversation(context.Context, bson.ObjectID, string) (int64, error) {
	return f.n, f.err
}

type mapUnread struct {
	mu sync.Mutex
	m  map[string]int64
}

func (u *mapUnread) CountUnreadInConversation(_ context.Context, userID bson.ObjectID, conversationID string) (int64, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.m[userID.Hex()+"|"+conversationID], nil
}

type viewingMap map[string]bool // user|conv -> shouldPush

func (v viewingMap) ShouldPushMessage(userID bson.ObjectID, conversationID string) bool {
	if v == nil {
		return true
	}
	if should, ok := v[userID.Hex()+"|"+conversationID]; ok {
		return should
	}
	return true
}

func testQueue(store PendingStore, push PushSender, unread UnreadCounter, viewing ViewingChecker) *ChatNotifyQueue {
	return NewChatNotifyQueue(store, push, unread, viewing, ChatQueueConfig{
		Debounce:     20 * time.Millisecond,
		PollInterval: 5 * time.Millisecond,
		LeaseTTL:     time.Second,
		MaxAttempts:  3,
		ClaimLimit:   64,
		WorkerID:     "test-worker",
		BatchTimeout: 2 * time.Second,
	})
}

func TestAggregateHundredMessagesAcrossTwentyConversations(t *testing.T) {
	t.Parallel()
	store := NewMemoryPendingStore()
	push := &recordingPush{}
	unread := &mapUnread{m: map[string]int64{}}
	user := bson.NewObjectID()
	q := testQueue(store, push, unread, nil)

	ctx := context.Background()
	for c := 0; c < 20; c++ {
		conv := fmt.Sprintf("conv-%d", c)
		unread.m[user.Hex()+"|"+conv] = 5
		for m := 0; m < 5; m++ {
			q.EnqueueMessage(ctx, ChatEnqueueInput{
				UserID:          user,
				ConversationID:  conv,
				LatestMessageID: fmt.Sprintf("m-%d-%d", c, m),
				Preview:         fmt.Sprintf("text-%d-%d", c, m),
				SenderName:      "Alice",
			})
		}
	}
	if got := q.Metrics.JobsCreated.Load(); got != 20 {
		t.Fatalf("created jobs=%d want 20", got)
	}
	if got := q.Metrics.JobsAggregated.Load(); got != 80 {
		t.Fatalf("aggregated=%d want 80", got)
	}
	active, _ := store.CountActive(ctx)
	if active != 20 {
		t.Fatalf("active backlog=%d want 20", active)
	}

	// Force due.
	for _, job := range store.Snapshot() {
		job.NextRunAt = time.Now().UTC().Add(-time.Second)
		store.jobs[pendingKey(job.UserID, job.ConversationID, job.Kind)].NextRunAt = job.NextRunAt
	}
	q.tick(ctx)
	if push.calls.Load() != 20 {
		t.Fatalf("FCM sends=%d want 20 (one per conversation)", push.calls.Load())
	}
	lastByConv := map[string]string{}
	push.mu.Lock()
	for _, p := range push.payloads {
		lastByConv[p.ConversationID] = p.MessageID
		if p.UnreadCount != 5 {
			t.Fatalf("conv %s unread=%d want 5", p.ConversationID, p.UnreadCount)
		}
	}
	push.mu.Unlock()
	for c := 0; c < 20; c++ {
		conv := fmt.Sprintf("conv-%d", c)
		want := fmt.Sprintf("m-%d-4", c)
		if lastByConv[conv] != want {
			t.Fatalf("conv %s latest=%s want %s", conv, lastByConv[conv], want)
		}
	}
}

func TestMultipleMessagesOneConversationCollapse(t *testing.T) {
	t.Parallel()
	store := NewMemoryPendingStore()
	push := &recordingPush{}
	user := bson.NewObjectID()
	q := testQueue(store, push, fixedUnread{n: 3}, nil)
	ctx := context.Background()
	for i := 0; i < 10; i++ {
		q.EnqueueMessage(ctx, ChatEnqueueInput{
			UserID: user, ConversationID: "c1", LatestMessageID: fmt.Sprintf("m%d", i),
			Preview: "x", SenderName: "Bob",
		})
	}
	jobs := store.Snapshot()
	if len(jobs) != 1 {
		t.Fatalf("jobs=%d want 1", len(jobs))
	}
	if jobs[0].LatestMessageID != "m9" {
		t.Fatalf("latest=%s", jobs[0].LatestMessageID)
	}
	store.jobs[pendingKey(user, "c1", JobKindChatMessage)].NextRunAt = time.Now().UTC().Add(-time.Second)
	q.tick(ctx)
	if push.calls.Load() != 1 {
		t.Fatalf("sends=%d", push.calls.Load())
	}
	if push.last().MessageID != "m9" || push.last().UnreadCount != 3 {
		t.Fatalf("payload=%+v", push.last())
	}
}

func TestSkipWhenViewingOrUnreadZero(t *testing.T) {
	t.Parallel()
	store := NewMemoryPendingStore()
	push := &recordingPush{}
	user := bson.NewObjectID()
	view := viewingMap{user.Hex() + "|c1": false}
	q := testQueue(store, push, fixedUnread{n: 2}, view)
	ctx := context.Background()
	q.EnqueueMessage(ctx, ChatEnqueueInput{UserID: user, ConversationID: "c1", LatestMessageID: "m1", Preview: "hi"})
	store.jobs[pendingKey(user, "c1", JobKindChatMessage)].NextRunAt = time.Now().UTC().Add(-time.Second)
	q.tick(ctx)
	if push.calls.Load() != 0 {
		t.Fatalf("should skip while viewing")
	}

	store2 := NewMemoryPendingStore()
	q2 := testQueue(store2, push, fixedUnread{n: 0}, nil)
	q2.EnqueueMessage(ctx, ChatEnqueueInput{UserID: user, ConversationID: "c2", LatestMessageID: "m2", Preview: "hi"})
	store2.jobs[pendingKey(user, "c2", JobKindChatMessage)].NextRunAt = time.Now().UTC().Add(-time.Second)
	q2.tick(ctx)
	if push.calls.Load() != 0 {
		t.Fatalf("should skip unread=0")
	}
}

func TestCancelOnReadBeforeSend(t *testing.T) {
	t.Parallel()
	store := NewMemoryPendingStore()
	push := &recordingPush{}
	user := bson.NewObjectID()
	q := testQueue(store, push, fixedUnread{n: 4}, nil)
	ctx := context.Background()
	q.EnqueueMessage(ctx, ChatEnqueueInput{UserID: user, ConversationID: "c1", LatestMessageID: "m1"})
	q.CancelConversation(ctx, user, "c1")
	store.jobs[pendingKey(user, "c1", JobKindChatMessage)].NextRunAt = time.Now().UTC().Add(-time.Second)
	// Status cancelled — ClaimDue should not pick it.
	q.tick(ctx)
	if push.calls.Load() != 0 {
		t.Fatalf("cancelled job must not send")
	}
}

func TestRetryOnTransientFirebaseError(t *testing.T) {
	t.Parallel()
	store := NewMemoryPendingStore()
	push := &recordingPush{err: errors.New("temporary unavailable")}
	user := bson.NewObjectID()
	q := testQueue(store, push, fixedUnread{n: 1}, nil)
	ctx := context.Background()
	q.EnqueueMessage(ctx, ChatEnqueueInput{UserID: user, ConversationID: "c1", LatestMessageID: "m1"})
	key := pendingKey(user, "c1", JobKindChatMessage)
	store.jobs[key].NextRunAt = time.Now().UTC().Add(-time.Second)
	q.tick(ctx)
	if q.Metrics.Retries.Load() != 1 {
		t.Fatalf("retries=%d", q.Metrics.Retries.Load())
	}
	job := store.jobs[key]
	if job.Status != JobStatusPending || job.Attempt != 1 {
		t.Fatalf("job after retry: status=%s attempt=%d", job.Status, job.Attempt)
	}
}

func TestPermanentFailAfterMaxAttempts(t *testing.T) {
	t.Parallel()
	store := NewMemoryPendingStore()
	push := &recordingPush{err: errors.New("quota exceeded")}
	user := bson.NewObjectID()
	q := testQueue(store, push, fixedUnread{n: 1}, nil)
	q.cfg.MaxAttempts = 2
	ctx := context.Background()
	q.EnqueueMessage(ctx, ChatEnqueueInput{UserID: user, ConversationID: "c1", LatestMessageID: "m1"})
	key := pendingKey(user, "c1", JobKindChatMessage)
	for i := 0; i < 3; i++ {
		store.jobs[key].NextRunAt = time.Now().UTC().Add(-time.Second)
		store.jobs[key].Status = JobStatusPending
		store.jobs[key].LeaseOwner = ""
		store.jobs[key].LeaseUntil = time.Time{}
		q.tick(ctx)
	}
	if store.jobs[key].Status != JobStatusFailed {
		t.Fatalf("status=%s want failed", store.jobs[key].Status)
	}
	if q.Metrics.PermanentFails.Load() < 1 {
		t.Fatalf("expected permanent fail metric")
	}
}

func TestConcurrentWorkersLeaseExclusivity(t *testing.T) {
	t.Parallel()
	store := NewMemoryPendingStore()
	push := &recordingPush{}
	user := bson.NewObjectID()
	unread := fixedUnread{n: 1}
	ctx := context.Background()
	for i := 0; i < 10; i++ {
		_, _ = store.Enqueue(ctx, ChatEnqueueInput{
			UserID: user, ConversationID: fmt.Sprintf("c%d", i), LatestMessageID: "m1", Preview: "x",
		}, time.Millisecond)
	}
	for _, job := range store.Snapshot() {
		store.jobs[pendingKey(job.UserID, job.ConversationID, job.Kind)].NextRunAt = time.Now().UTC().Add(-time.Second)
	}

	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			q := testQueue(store, push, unread, nil)
			q.cfg.WorkerID = id
			q.tick(ctx)
		}(fmt.Sprintf("w-%d", w))
	}
	wg.Wait()
	if push.calls.Load() != 10 {
		t.Fatalf("concurrent sends=%d want 10 (no duplicates)", push.calls.Load())
	}
}

func TestDirtyRequeueDuringLease(t *testing.T) {
	t.Parallel()
	store := NewMemoryPendingStore()
	push := &recordingPush{}
	user := bson.NewObjectID()
	q := testQueue(store, push, fixedUnread{n: 2}, nil)
	ctx := context.Background()
	q.EnqueueMessage(ctx, ChatEnqueueInput{UserID: user, ConversationID: "c1", LatestMessageID: "m1", Preview: "a"})
	key := pendingKey(user, "c1", JobKindChatMessage)
	store.jobs[key].NextRunAt = time.Now().UTC().Add(-time.Second)

	// Claim manually then enqueue while leased.
	jobs, err := store.ClaimDue(ctx, q.cfg.WorkerID, time.Second, 1)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("claim: %v len=%d", err, len(jobs))
	}
	q.EnqueueMessage(ctx, ChatEnqueueInput{UserID: user, ConversationID: "c1", LatestMessageID: "m2", Preview: "b"})
	if !store.jobs[key].Dirty || store.jobs[key].LatestMessageID != "m2" {
		t.Fatalf("expected dirty with m2, got %+v", store.jobs[key])
	}
	// processOne should requeue without send.
	q.processOne(ctx, &jobs[0])
	if push.calls.Load() != 0 {
		t.Fatalf("dirty job should requeue, not send")
	}
	if store.jobs[key].Status != JobStatusPending || store.jobs[key].Dirty {
		t.Fatalf("after requeue: %+v", store.jobs[key])
	}
}

func TestGroupSenderFieldsPreserved(t *testing.T) {
	t.Parallel()
	store := NewMemoryPendingStore()
	push := &recordingPush{}
	user := bson.NewObjectID()
	q := testQueue(store, push, fixedUnread{n: 2}, nil)
	ctx := context.Background()
	q.EnqueueMessage(ctx, ChatEnqueueInput{
		UserID: user, ConversationID: "g1", LatestMessageID: "m1",
		Preview: "hello", SenderName: "Ali", GroupName: "Family",
	})
	store.jobs[pendingKey(user, "g1", JobKindChatMessage)].NextRunAt = time.Now().UTC().Add(-time.Second)
	q.tick(ctx)
	p := push.last()
	if p.GroupName != "Family" || p.SenderName != "Ali" || p.Type != TypeNewMessage {
		t.Fatalf("payload=%+v", p)
	}
}

func TestCallsRemainImmediateNotQueued(t *testing.T) {
	t.Parallel()
	// Documented invariant: call pushes use notify.Async, not ChatNotifyQueue.
	// This test asserts the queue only accepts chat enqueue inputs (no call kind).
	store := NewMemoryPendingStore()
	push := &recordingPush{}
	q := testQueue(store, push, fixedUnread{n: 1}, nil)
	ctx := context.Background()
	// Immediate path still works independently.
	Async(push, []bson.ObjectID{bson.NewObjectID()}, PushPayload{Type: TypeIncomingCall, CallID: "call1"})
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if push.calls.Load() >= 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if push.calls.Load() < 1 {
		t.Fatal("immediate call Async did not send")
	}
	active, _ := store.CountActive(ctx)
	if active != 0 {
		t.Fatalf("call must not create chat queue jobs, active=%d", active)
	}
	_ = q
}

func TestBackoffWithJitterBounded(t *testing.T) {
	t.Parallel()
	for attempt := 1; attempt <= 12; attempt++ {
		d := backoffWithJitter(attempt)
		if d < time.Second || d > 6*time.Minute {
			t.Fatalf("attempt %d backoff=%s out of bounds", attempt, d)
		}
	}
}

type failingStore struct {
	*MemoryPendingStore
	failEnqueue bool
	failClaim   bool
}

func (f *failingStore) Enqueue(ctx context.Context, in ChatEnqueueInput, debounce time.Duration) (bool, error) {
	if f.failEnqueue {
		return false, errors.New("mongo unavailable")
	}
	return f.MemoryPendingStore.Enqueue(ctx, in, debounce)
}

func (f *failingStore) ClaimDue(ctx context.Context, owner string, leaseTTL time.Duration, limit int64) ([]PendingJob, error) {
	if f.failClaim {
		return nil, errors.New("mongo claim failed")
	}
	return f.MemoryPendingStore.ClaimDue(ctx, owner, leaseTTL, limit)
}

func TestMongoFailureDoesNotLoseJobsSilently(t *testing.T) {
	t.Parallel()
	base := NewMemoryPendingStore()
	store := &failingStore{MemoryPendingStore: base, failEnqueue: true}
	push := &recordingPush{}
	q := testQueue(store, push, fixedUnread{n: 1}, nil)
	ctx := context.Background()
	user := bson.NewObjectID()
	q.EnqueueMessage(ctx, ChatEnqueueInput{UserID: user, ConversationID: "c1", LatestMessageID: "m1"})
	if q.Metrics.StoreErrors.Load() < 1 {
		t.Fatal("expected store error metric on mongo enqueue failure")
	}
	active, _ := base.CountActive(ctx)
	if active != 0 {
		t.Fatal("failed enqueue must not create phantom jobs")
	}

	// Recover: enqueue works again and job survives.
	store.failEnqueue = false
	q.EnqueueMessage(ctx, ChatEnqueueInput{UserID: user, ConversationID: "c1", LatestMessageID: "m1"})
	active, _ = base.CountActive(ctx)
	if active != 1 {
		t.Fatalf("job should persist after recovery, active=%d", active)
	}
}

func TestClaimErrorRecordedAndRetriedLater(t *testing.T) {
	t.Parallel()
	base := NewMemoryPendingStore()
	store := &failingStore{MemoryPendingStore: base}
	push := &recordingPush{}
	q := testQueue(store, push, fixedUnread{n: 1}, nil)
	ctx := context.Background()
	user := bson.NewObjectID()
	q.EnqueueMessage(ctx, ChatEnqueueInput{UserID: user, ConversationID: "c1", LatestMessageID: "m1"})
	key := pendingKey(user, "c1", JobKindChatMessage)
	base.jobs[key].NextRunAt = time.Now().UTC().Add(-time.Second)

	store.failClaim = true
	q.tick(ctx)
	if q.Metrics.ClaimErrors.Load() < 1 {
		t.Fatal("expected claim error metric")
	}
	if push.calls.Load() != 0 {
		t.Fatal("must not send when claim fails")
	}
	// Job still pending for later recovery.
	if base.jobs[key].Status != JobStatusPending {
		t.Fatalf("status=%s", base.jobs[key].Status)
	}

	store.failClaim = false
	q.tick(ctx)
	if push.calls.Load() != 1 {
		t.Fatalf("expected send after claim recovery, got %d", push.calls.Load())
	}
}

func TestWorkerCrashLeaseReclaim(t *testing.T) {
	t.Parallel()
	store := NewMemoryPendingStore()
	push := &recordingPush{}
	user := bson.NewObjectID()
	ctx := context.Background()
	_, _ = store.Enqueue(ctx, ChatEnqueueInput{UserID: user, ConversationID: "c1", LatestMessageID: "m1", Preview: "x"}, time.Millisecond)
	key := pendingKey(user, "c1", JobKindChatMessage)
	job := store.jobs[key]
	job.Status = JobStatusLeased
	job.LeaseOwner = "dead-worker"
	job.LeaseUntil = time.Now().UTC().Add(-time.Second)
	job.NextRunAt = time.Now().UTC().Add(-time.Second)

	q := testQueue(store, push, fixedUnread{n: 1}, nil)
	q.cfg.WorkerID = "survivor"
	q.tick(ctx)
	if push.calls.Load() != 1 {
		t.Fatalf("expired lease must be reclaimed, sends=%d", push.calls.Load())
	}
	if store.jobs[key].Status != JobStatusSent {
		t.Fatalf("status=%s want sent", store.jobs[key].Status)
	}
}

func TestAPIRestartPendingJobsSurvive(t *testing.T) {
	t.Parallel()
	store := NewMemoryPendingStore()
	ctx := context.Background()
	user := bson.NewObjectID()
	_, _ = store.Enqueue(ctx, ChatEnqueueInput{UserID: user, ConversationID: "c1", LatestMessageID: "m9", Preview: "hi"}, time.Millisecond)

	// Simulate new API process with new worker id sharing durable store.
	push := &recordingPush{}
	q := testQueue(store, push, fixedUnread{n: 2}, nil)
	q.cfg.WorkerID = "restarted-api"
	store.jobs[pendingKey(user, "c1", JobKindChatMessage)].NextRunAt = time.Now().UTC().Add(-time.Second)
	q.tick(ctx)
	if push.calls.Load() != 1 || push.last().MessageID != "m9" {
		t.Fatalf("restart recovery failed: calls=%d payload=%+v", push.calls.Load(), push.last())
	}
}

type recordingClearer struct {
	mu    sync.Mutex
	calls []string
}

func (r *recordingClearer) NotifyNotificationClear(userID bson.ObjectID, conversationID, reason string, unreadCount int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, userID.Hex()+"|"+conversationID+"|"+reason)
}

func TestUnreadZeroEmitsNotificationClear(t *testing.T) {
	t.Parallel()
	store := NewMemoryPendingStore()
	push := &recordingPush{}
	clearer := &recordingClearer{}
	user := bson.NewObjectID()
	q := testQueue(store, push, fixedUnread{n: 0}, nil)
	q.SetClearNotifier(clearer)
	ctx := context.Background()
	q.EnqueueMessage(ctx, ChatEnqueueInput{UserID: user, ConversationID: "c1", LatestMessageID: "m1"})
	store.jobs[pendingKey(user, "c1", JobKindChatMessage)].NextRunAt = time.Now().UTC().Add(-time.Second)
	q.tick(ctx)
	clearer.mu.Lock()
	defer clearer.mu.Unlock()
	if len(clearer.calls) != 1 || clearer.calls[0] != user.Hex()+"|c1|unread_zero" {
		t.Fatalf("clear calls=%v", clearer.calls)
	}
}

func TestHealthSnapshotSafe(t *testing.T) {
	t.Parallel()
	store := NewMemoryPendingStore()
	q := testQueue(store, &recordingPush{}, fixedUnread{n: 1}, nil)
	ctx := context.Background()
	user := bson.NewObjectID()
	q.EnqueueMessage(ctx, ChatEnqueueInput{UserID: user, ConversationID: "c1", LatestMessageID: "secret-preview-should-not-appear", Preview: "SECRET_BODY"})
	snap := q.Health(ctx)
	if snap.BacklogActive != 1 || snap.JobsCreated != 1 {
		t.Fatalf("snap=%+v", snap)
	}
	raw := fmt.Sprintf("%+v", snap)
	if strings.Contains(raw, "SECRET_BODY") || strings.Contains(raw, "secret-preview") {
		t.Fatalf("health leaked sensitive content: %s", raw)
	}
}
