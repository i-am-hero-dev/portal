// Package testutil holds an in-memory push.Storage and a fake sender for
// service and handler tests (the Mongo storage has its own integration test).
package testutil

import (
	"context"
	"errors"
	"slices"
	"sync"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/push"
	"iamhero.dev/internal/push/model"
	"iamhero.dev/pkg/tenant"
)

var (
	_ push.Storage = (*MemStore)(nil)
	_ push.Sender  = (*FakeSender)(nil)
)

// MemStore keeps subscriptions in a slice; safe for concurrent use.
type MemStore struct {
	mu   sync.Mutex
	subs []*model.Subscription
}

// Upsert replaces the subscription with the same endpoint or adds one.
func (m *MemStore) Upsert(_ context.Context, s *model.Subscription) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, old := range m.subs {
		if old.Endpoint == s.Endpoint {
			if old.TenantID != s.TenantID || old.UserID != s.UserID {
				return push.ErrEndpointTaken // same rule as the Mongo storage
			}
			old.TenantID, old.UserID, old.P256dh, old.Auth, old.UserAgent = s.TenantID, s.UserID, s.P256dh, s.Auth, s.UserAgent
			s.ID, s.CreatedAt = old.ID, old.CreatedAt
			return nil
		}
	}
	s.ID = bson.NewObjectID()
	cp := *s
	m.subs = append(m.subs, &cp)
	return nil
}

func (m *MemStore) list(match func(*model.Subscription) bool) []*model.Subscription {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []*model.Subscription{}
	for _, s := range m.subs {
		if match(s) {
			cp := *s
			out = append(out, &cp)
		}
	}
	return out
}

// ListByUser lists the user's devices of the context tenant.
func (m *MemStore) ListByUser(ctx context.Context, userID string) ([]*model.Subscription, error) {
	tid := tenant.MustGet(ctx)
	return m.list(func(s *model.Subscription) bool { return s.TenantID == tid && s.UserID == userID }), nil
}

// ListForUser lists the user's devices in every tenant.
func (m *MemStore) ListForUser(_ context.Context, userID string) ([]*model.Subscription, error) {
	return m.list(func(s *model.Subscription) bool { return s.UserID == userID }), nil
}

// ListByTenant lists the context tenant's devices; no tenant is an error.
func (m *MemStore) ListByTenant(ctx context.Context) ([]*model.Subscription, error) {
	tid := tenant.Get(ctx)
	if tid == "" {
		return nil, errors.New("tenant missing from context")
	}
	return m.list(func(s *model.Subscription) bool { return s.TenantID == tid }), nil
}

// DeleteByEndpoint removes the user's device with that endpoint.
func (m *MemStore) DeleteByEndpoint(ctx context.Context, userID, endpoint string) error {
	tid := tenant.MustGet(ctx)
	m.remove(func(s *model.Subscription) bool {
		return s.TenantID == tid && s.UserID == userID && s.Endpoint == endpoint
	})
	return nil
}

// DeleteByID removes the user's device with that id.
func (m *MemStore) DeleteByID(ctx context.Context, userID string, id bson.ObjectID) error {
	tid := tenant.MustGet(ctx)
	if m.remove(func(s *model.Subscription) bool { return s.TenantID == tid && s.UserID == userID && s.ID == id }) == 0 {
		return push.ErrNotFound
	}
	return nil
}

// Forget removes a device by id within the context tenant.
func (m *MemStore) Forget(ctx context.Context, id bson.ObjectID) error {
	tid := tenant.Get(ctx)
	if tid == "" {
		return errors.New("tenant missing from context")
	}
	m.remove(func(s *model.Subscription) bool { return s.TenantID == tid && s.ID == id })
	return nil
}

func (m *MemStore) remove(match func(*model.Subscription) bool) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	before := len(m.subs)
	m.subs = slices.DeleteFunc(m.subs, match)
	return before - len(m.subs)
}

// EnsureIndexes does nothing.
func (m *MemStore) EnsureIndexes(context.Context) error { return nil }

// Count is the number of stored subscriptions.
func (m *MemStore) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.subs)
}

// FakeSender records payloads and answers with a status per endpoint (default 201).
type FakeSender struct {
	mu     sync.Mutex
	Status map[string]int
	Sent   map[string][][]byte // endpoint -> payloads
}

// Send records the payload and returns the configured status.
func (f *FakeSender) Send(_ context.Context, sub *model.Subscription, payload []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Sent == nil {
		f.Sent = map[string][][]byte{}
	}
	f.Sent[sub.Endpoint] = append(f.Sent[sub.Endpoint], payload)
	if st, ok := f.Status[sub.Endpoint]; ok {
		return st, nil
	}
	return 201, nil
}

// Total is how many payloads were sent in all.
func (f *FakeSender) Total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, p := range f.Sent {
		n += len(p)
	}
	return n
}
