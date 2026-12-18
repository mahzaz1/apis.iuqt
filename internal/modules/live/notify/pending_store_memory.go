package notify

import (
	"context"
	"sort"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// MemoryPendingStore is an in-memory PendingStore for unit tests.
type MemoryPendingStore struct {
	mu   sync.Mutex
	jobs map[string]*PendingJob // key: user|conv|kind
}

// NewMemoryPendingStore creates an empty memory store.
func NewMemoryPendingStore() *MemoryPendingStore {
	return &MemoryPendingStore{jobs: make(map[string]*PendingJob)}
}

func pendingKey(userID bson.ObjectID, conversationID, kind string) string {
	return userID.Hex() + "|" + conversationID + "|" + kind
}

func (s *MemoryPendingStore) EnsureIndexes(context.Context) error { return nil }

func (s *MemoryPendingStore) Enqueue(_ context.Context, in ChatEnqueueInput, debounce time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.UserID.IsZero() || in.ConversationID == "" || in.LatestMessageID == "" {
		return false, nil
	}
	if debounce <= 0 {
		debounce = 2 * time.Second
	}
	now := time.Now().UTC()
	key := pendingKey(in.UserID, in.ConversationID, JobKindChatMessage)
	if job, ok := s.jobs[key]; ok && job.Status == JobStatusLeased && job.LeaseUntil.After(now) {
		job.LatestMessageID = in.LatestMessageID
		job.MessageType = in.MessageType
		job.Preview = in.Preview
		job.SenderID = in.SenderID
		job.SenderName = in.SenderName
		job.GroupName = in.GroupName
		job.Dirty = true
		job.UpdatedAt = now
		job.TerminalAt = nil
		return false, nil
	}
	created := true
	job, ok := s.jobs[key]
	if ok && (job.Status == JobStatusPending || job.Status == JobStatusLeased) {
		created = false
	}
	if !ok {
		job = &PendingJob{
			ID:             bson.NewObjectID(),
			UserID:         in.UserID,
			ConversationID: in.ConversationID,
			Kind:           JobKindChatMessage,
			CreatedAt:      now,
		}
		s.jobs[key] = job
	}
	job.LatestMessageID = in.LatestMessageID
	job.MessageType = in.MessageType
	job.Preview = in.Preview
	job.SenderID = in.SenderID
	job.SenderName = in.SenderName
	job.GroupName = in.GroupName
	job.Status = JobStatusPending
	job.NextRunAt = now.Add(debounce)
	job.Dirty = false
	job.LastError = ""
	job.LeaseOwner = ""
	job.LeaseUntil = time.Time{}
	job.TerminalAt = nil
	job.UpdatedAt = now
	job.Attempt = 0
	return created, nil
}

func (s *MemoryPendingStore) CancelConversation(_ context.Context, userID bson.ObjectID, conversationID string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	var n int64
	for _, job := range s.jobs {
		if job.UserID != userID || job.ConversationID != conversationID || job.Kind != JobKindChatMessage {
			continue
		}
		if job.Status != JobStatusPending && job.Status != JobStatusLeased {
			continue
		}
		job.Status = JobStatusCancelled
		job.Dirty = false
		job.LeaseOwner = ""
		job.LeaseUntil = time.Time{}
		job.UpdatedAt = now
		t := now.Add(7 * 24 * time.Hour)
		job.TerminalAt = &t
		n++
	}
	return n, nil
}

func (s *MemoryPendingStore) ClaimDue(_ context.Context, owner string, leaseTTL time.Duration, limit int64) ([]PendingJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if leaseTTL <= 0 {
		leaseTTL = 30 * time.Second
	}
	if limit <= 0 {
		limit = 32
	}
	now := time.Now().UTC()
	candidates := make([]*PendingJob, 0)
	for _, job := range s.jobs {
		switch job.Status {
		case JobStatusPending:
			if job.NextRunAt.After(now) {
				continue
			}
			if !job.LeaseUntil.IsZero() && job.LeaseUntil.After(now) {
				continue
			}
		case JobStatusLeased:
			// Reclaim abandoned leases after worker crash / restart.
			if job.LeaseUntil.IsZero() || job.LeaseUntil.After(now) {
				continue
			}
		default:
			continue
		}
		candidates = append(candidates, job)
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].NextRunAt.Before(candidates[j].NextRunAt)
	})
	out := make([]PendingJob, 0, limit)
	for _, job := range candidates {
		if int64(len(out)) >= limit {
			break
		}
		job.Status = JobStatusLeased
		job.LeaseOwner = owner
		job.LeaseUntil = now.Add(leaseTTL)
		job.UpdatedAt = now
		cp := *job
		out = append(out, cp)
	}
	return out, nil
}

func (s *MemoryPendingStore) Refresh(_ context.Context, id bson.ObjectID) (*PendingJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, job := range s.jobs {
		if job.ID == id {
			cp := *job
			return &cp, nil
		}
	}
	return nil, nil
}

func (s *MemoryPendingStore) CompleteSent(_ context.Context, id bson.ObjectID, owner string) (bool, error) {
	return s.finish(id, owner, JobStatusSent, "", 7*24*time.Hour)
}

func (s *MemoryPendingStore) RequeueDirty(_ context.Context, id bson.ObjectID, owner string, debounce time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if debounce <= 0 {
		debounce = 2 * time.Second
	}
	now := time.Now().UTC()
	for _, job := range s.jobs {
		if job.ID != id || job.LeaseOwner != owner || job.Status != JobStatusLeased || !job.Dirty {
			continue
		}
		job.Status = JobStatusPending
		job.Dirty = false
		job.NextRunAt = now.Add(debounce)
		job.LeaseOwner = ""
		job.LeaseUntil = time.Time{}
		job.UpdatedAt = now
		return true, nil
	}
	return false, nil
}

func (s *MemoryPendingStore) ScheduleRetry(_ context.Context, id bson.ObjectID, owner string, attempt int, nextRun time.Time, lastErr string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	for _, job := range s.jobs {
		if job.ID != id || job.LeaseOwner != owner || job.Status != JobStatusLeased {
			continue
		}
		job.Status = JobStatusPending
		job.Attempt = attempt
		job.NextRunAt = nextRun.UTC()
		job.LastError = truncateErr(lastErr)
		job.LeaseOwner = ""
		job.LeaseUntil = time.Time{}
		job.UpdatedAt = now
		return true, nil
	}
	return false, nil
}

func (s *MemoryPendingStore) MarkFailed(_ context.Context, id bson.ObjectID, owner string, lastErr string) (bool, error) {
	return s.finish(id, owner, JobStatusFailed, lastErr, 7*24*time.Hour)
}

func (s *MemoryPendingStore) finish(id bson.ObjectID, owner, status, lastErr string, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	for _, job := range s.jobs {
		if job.ID != id || job.LeaseOwner != owner || job.Status != JobStatusLeased {
			continue
		}
		job.Status = status
		job.LeaseOwner = ""
		job.LeaseUntil = time.Time{}
		job.Dirty = false
		job.UpdatedAt = now
		t := now.Add(ttl)
		job.TerminalAt = &t
		if lastErr != "" {
			job.LastError = truncateErr(lastErr)
		}
		return true, nil
	}
	return false, nil
}

func (s *MemoryPendingStore) CountActive(context.Context) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for _, job := range s.jobs {
		if job.Status == JobStatusPending || job.Status == JobStatusLeased {
			n++
		}
	}
	return n, nil
}

func (s *MemoryPendingStore) CountByStatus(context.Context) (map[string]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int64{}
	for _, job := range s.jobs {
		out[job.Status]++
	}
	return out, nil
}

// Snapshot returns a copy of all jobs (tests).
func (s *MemoryPendingStore) Snapshot() []PendingJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]PendingJob, 0, len(s.jobs))
	for _, job := range s.jobs {
		out = append(out, *job)
	}
	return out
}
