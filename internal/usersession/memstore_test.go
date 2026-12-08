package usersession_test

import (
	"context"
	"sort"
	"sync"
	"time"

	"iamhero.dev/internal/usersession"
	"iamhero.dev/pkg/tenant"
)

// memStore is an in-memory usersession.Storage.
type memStore struct {
	mu   sync.Mutex
	rows map[string]*usersession.Session
}

func newMemStore() *memStore { return &memStore{rows: map[string]*usersession.Session{}} }

func (m *memStore) Create(_ context.Context, s *usersession.Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *s
	m.rows[s.ID] = &cp
	return nil
}

func (m *memStore) FindByID(_ context.Context, id string) (*usersession.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.rows[id]; ok {
		cp := *r
		return &cp, nil
	}
	return nil, usersession.ErrNotFound
}

func (m *memStore) ListByTenant(ctx context.Context, now time.Time) ([]*usersession.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*usersession.Session
	for _, r := range m.rows {
		if r.TenantID == tenant.Get(ctx) && r.ExpiresAt.After(now) {
			cp := *r
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (m *memStore) Delete(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.rows[id]; ok && r.TenantID == tenant.Get(ctx) {
		delete(m.rows, id)
		return nil
	}
	return usersession.ErrNotFound
}

func (m *memStore) Touch(_ context.Context, id string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.rows[id]; ok {
		r.LastSeenAt = at
	}
	return nil
}

func (m *memStore) EnsureIndexes(context.Context) error { return nil }
