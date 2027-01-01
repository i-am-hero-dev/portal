package handlers_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	tmocks "iamhero.dev/internal/runner/temporal/mocks"
)

// postsLimit allows n posts, then says no (the per-run rate limit).
type postsLimit struct {
	store *mocks.Limiter
	left  atomic.Int64
}

func newPostsLimit(t *testing.T, n int64) *postsLimit {
	t.Helper()
	p := &postsLimit{store: mocks.NewLimiter(t)}
	p.left.Store(n)
	p.store.EXPECT().Allow(anything, anything, anything, anything).
		RunAndReturn(func(context.Context, string, int64, time.Duration) (bool, error) {
			return p.left.Add(-1) >= 0, nil
		}).Maybe()
	return p
}

// expireDuringLimit expires the run after Append reads it but before it attempts the log write.
func expireDuringLimit(t *testing.T, run *model.Run) *mocks.Limiter {
	t.Helper()
	m := mocks.NewLimiter(t)
	m.EXPECT().Allow(anything, anything, anything, anything).
		RunAndReturn(func(ctx context.Context, _ string, _ int64, _ time.Duration) (bool, error) {
			return lastRuns.ExpireKeeper(ctx, run, run.LastBeatAt.Add(model.ReadoptionTimeout))
		}).Once()
	return m
}

// revocations are the run ids whose tokens the workflow's activity revoked.
type revocations struct {
	store   *tmocks.TokenRevoker
	mu      sync.Mutex
	revoked []string
}

func newRevocations(t *testing.T) *revocations {
	t.Helper()
	r := &revocations{store: tmocks.NewTokenRevoker(t)}
	r.store.EXPECT().RevokeRun(anything, "alice", anything, anything).
		RunAndReturn(func(_ context.Context, _, id string, _ time.Time) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.revoked = append(r.revoked, id)
			return nil
		}).Maybe()
	return r
}
