// Package testutil holds an in-memory runner.Storage for handler and
// service tests (the Mongo storage has its own integration test).
package testutil

import (
	"context"
	"slices"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

var _ runner.Storage = (*MemStore)(nil)

// MemStore keeps runners in a map; safe for concurrent use.
type MemStore struct {
	mu sync.Mutex
	rs []*model.Runner
}

// Create adds r with a new id.
func (m *MemStore) Create(_ context.Context, r *model.Runner) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r.ID = bson.NewObjectID()
	cp := *r
	m.rs = append(m.rs, &cp)
	return nil
}

// FindByTenant lists the ctx tenant's runners, newest first.
func (m *MemStore) FindByTenant(ctx context.Context) ([]*model.Runner, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []*model.Runner{}
	for _, r := range slices.Backward(m.rs) {
		if r.TenantID == tenant.MustGet(ctx) {
			cp := *r
			out = append(out, &cp)
		}
	}
	return out, nil
}

// FindActive lists the ctx tenant's non-revoked runners, newest first.
func (m *MemStore) FindActive(ctx context.Context) ([]*model.Runner, error) {
	return m.byState(ctx, false)
}

// FindRevoked lists the ctx tenant's revoked runners, newest first.
func (m *MemStore) FindRevoked(ctx context.Context) ([]*model.Runner, error) {
	return m.byState(ctx, true)
}

// CountRevoked counts the ctx tenant's revoked runners.
func (m *MemStore) CountRevoked(ctx context.Context) (int, error) {
	rs, err := m.byState(ctx, true)
	return len(rs), err
}

func (m *MemStore) byState(ctx context.Context, revoked bool) ([]*model.Runner, error) {
	all, err := m.FindByTenant(ctx)
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, r := range all {
		if (r.RevokedAt != nil) == revoked {
			out = append(out, r)
		}
	}
	return out, nil
}

// FindActiveByHash finds a non-revoked runner by token hash.
func (m *MemStore) FindActiveByHash(_ context.Context, hash string) (*model.Runner, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rs {
		if r.TokenHash == hash && r.RevokedAt == nil {
			cp := *r
			return &cp, nil
		}
	}
	return nil, runner.ErrInvalidToken
}

// Revoke marks the ctx tenant's runner revoked.
func (m *MemStore) Revoke(ctx context.Context, id bson.ObjectID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rs {
		if r.ID == id && r.TenantID == tenant.MustGet(ctx) && r.RevokedAt == nil {
			r.RevokedAt = &at
			return nil
		}
	}
	return runner.ErrNotFound
}

// Touch stores status and last seen of a non-revoked runner.
func (m *MemStore) Touch(_ context.Context, id bson.ObjectID, st *model.Status, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rs {
		if r.ID == id && r.RevokedAt == nil {
			r.Status, r.LastSeenAt = *st, &at
			return nil
		}
	}
	return runner.ErrInvalidToken
}

// RequestRemove queues a removal (no tenant check in memory).
func (m *MemStore) RequestRemove(_ context.Context, id bson.ObjectID, req model.RemoveRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rs {
		if r.ID == id && r.RevokedAt == nil {
			r.Remove = append(r.Remove, req)
			now := time.Now()
			r.RemoveAt = &now
			return nil
		}
	}
	return errx.NotFound("runner not found")
}

// TakeRemove returns and clears the queued removals.
func (m *MemStore) TakeRemove(_ context.Context, id bson.ObjectID) ([]model.RemoveRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rs {
		if r.ID == id {
			out := r.Remove
			r.Remove = nil
			return out, nil
		}
	}
	return nil, nil
}

// RequestDefault stores the default-login request.
func (m *MemStore) RequestDefault(_ context.Context, id bson.ObjectID, profile string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rs {
		if r.ID == id && r.RevokedAt == nil {
			r.SetDefault, r.SetDefaultAt, r.DefaultResult = profile, time.Now(), nil
			return nil
		}
	}
	return errx.NotFound("runner not found")
}

// FinishDefault stores the answer and drops the waiting request.
func (m *MemStore) FinishDefault(_ context.Context, id bson.ObjectID, res model.DefaultChange) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rs {
		if r.ID == id && r.RevokedAt == nil && r.SetDefault == res.Profile {
			r.SetDefault, r.SetDefaultAt = "", time.Time{}
			r.DefaultResult = &res
			return true, nil
		}
	}
	return false, nil
}

// IsActive says whether a runner is not revoked.
func (m *MemStore) IsActive(_ context.Context, id bson.ObjectID) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rs {
		if r.ID == id {
			return r.RevokedAt == nil, nil
		}
	}
	return false, nil
}

// EnsureIndexes does nothing.
func (m *MemStore) EnsureIndexes(context.Context) error { return nil }
