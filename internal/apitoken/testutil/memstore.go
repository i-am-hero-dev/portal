// Package testutil provides an in-memory apitoken.Storage for tests.
package testutil

import (
	"context"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

var _ apitoken.Storage = (*MemStore)(nil)

// MemStore keeps tokens in a map; tenant filtering mirrors the Mongo storage.
type MemStore struct {
	mu     sync.Mutex
	Tokens map[bson.ObjectID]*model.Token
}

// NewMemStore creates an empty store.
func NewMemStore() *MemStore { return &MemStore{Tokens: map[bson.ObjectID]*model.Token{}} }

// Create stores a token.
func (m *MemStore) Create(_ context.Context, t *model.Token) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t.ID = bson.NewObjectID()
	m.Tokens[t.ID] = t
	return nil
}

// FindByTenant lists the context tenant's tokens.
func (m *MemStore) FindByTenant(ctx context.Context) ([]*model.Token, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []*model.Token{}
	for _, t := range m.Tokens {
		if t.TenantID == tenant.MustGet(ctx) && mine(ctx, t) {
			out = append(out, t)
		}
	}
	return out, nil
}

// FindActive lists the context tenant's non-revoked tokens.
func (m *MemStore) FindActive(ctx context.Context) ([]*model.Token, error) {
	return m.filter(ctx, func(t *model.Token) bool { return t.RevokedAt == nil })
}

// CountActiveOfPerson counts the person's non-revoked tokens in every tenant.
func (m *MemStore) CountActiveOfPerson(ctx context.Context) (int64, error) {
	me := actor.OwnerOr(ctx, tenant.MustGet(ctx))
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for _, t := range m.Tokens {
		if t.RevokedAt == nil && (t.UserID == me || (t.UserID == "" && t.TenantID == me)) {
			n++
		}
	}
	return n, nil
}

// FindRevoked lists revoked tokens, minus run and assistant tokens (as Mongo).
func (m *MemStore) FindRevoked(ctx context.Context) ([]*model.Token, error) {
	return m.filter(ctx, revoked)
}

// CountRevoked counts what FindRevoked lists.
func (m *MemStore) CountRevoked(ctx context.Context) (int, error) {
	l, err := m.filter(ctx, revoked)
	return len(l), err
}

// mine is the person filter of the Mongo storage: keys of the person behind
// the request, or of nobody known.
func mine(ctx context.Context, t *model.Token) bool {
	me := actor.Owner(ctx)
	return me == "" || t.OwnedBy(me)
}

func revoked(t *model.Token) bool {
	return t.RevokedAt != nil && !t.IsRun() && t.Name != "Assistant" && t.Purpose != apitoken.PurposeComputer
}

func (m *MemStore) filter(ctx context.Context, keep func(*model.Token) bool) ([]*model.Token, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []*model.Token{}
	for _, t := range m.Tokens {
		if t.TenantID == tenant.MustGet(ctx) && mine(ctx, t) && keep(t) {
			out = append(out, t)
		}
	}
	return out, nil
}

// FindActiveByHash finds a non-revoked token by hash.
func (m *MemStore) FindActiveByHash(_ context.Context, hash string) (*model.Token, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.Tokens {
		if t.Hash == hash && t.RevokedAt == nil {
			cp := *t
			return &cp, nil
		}
	}
	return nil, apitoken.ErrTokenNotFound
}

// Revoke revokes a token of the context tenant.
func (m *MemStore) Revoke(ctx context.Context, id bson.ObjectID, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.Tokens[id]
	if !ok || t.TenantID != tenant.MustGet(ctx) || !mine(ctx, t) || t.RevokedAt != nil {
		return apitoken.ErrTokenNotFound
	}
	t.RevokedAt = &at
	return nil
}

// IsRevoked tells whether id is a revoked token of the person.
func (m *MemStore) IsRevoked(ctx context.Context, id bson.ObjectID) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.Tokens[id]
	return ok && t.TenantID == tenant.MustGet(ctx) && mine(ctx, t) && t.RevokedAt != nil, nil
}

// TouchLastUsed records usage.
func (m *MemStore) TouchLastUsed(_ context.Context, id bson.ObjectID, at time.Time, ip string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.Tokens[id]; ok {
		t.LastUsedAt = &at
		if ip != "" {
			t.LastUsedIP = ip
		}
	}
	return nil
}

// RevokeStale revokes the person's open non-run tokens unused since before.
func (m *MemStore) RevokeStale(ctx context.Context, before, at time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	tid, n := tenant.MustGet(ctx), 0
	for _, t := range m.Tokens {
		if t.TenantID != tid || !mine(ctx, t) || t.RevokedAt != nil || t.RunID != "" || t.Purpose == apitoken.PurposeComputer {
			continue
		}
		last := t.CreatedAt
		if t.LastUsedAt != nil {
			last = *t.LastUsedAt
		}
		if last.Before(before) {
			t.RevokedAt = &at
			n++
		}
	}
	return n, nil
}

// EnsureIndexes is a no-op.
func (m *MemStore) EnsureIndexes(_ context.Context) error { return nil }

// ExtendRun moves the end of the run's live tokens to until, never closer.
func (m *MemStore) ExtendRun(_ context.Context, tenantID, runID string, now, until time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.Tokens {
		if t.TenantID == tenantID && t.RunID == runID && t.RevokedAt == nil && t.ExpiresAt != nil && t.ExpiresAt.After(now) && until.After(*t.ExpiresAt) {
			t.ExpiresAt = &until
		}
	}
	return nil
}

// RevokeRun revokes the run's tokens of tenantID.
func (m *MemStore) RevokeRun(_ context.Context, tenantID, runID string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.Tokens {
		if t.TenantID == tenantID && t.RunID == runID && t.RevokedAt == nil && !t.CreatedAt.After(at) {
			t.RevokedAt = &at
		}
	}
	return nil
}

// Rotate swaps an OAuth token's values (see MongoStorage.Rotate).
func (m *MemStore) Rotate(_ context.Context, r *apitoken.Rotation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.Tokens {
		if t.RefreshHash == r.OldRefreshHash && t.OAuthClientID == r.ClientID && t.RevokedAt == nil &&
			t.ExpiresAt != nil && t.ExpiresAt.After(r.Now) {
			t.Hash, t.RefreshHash, t.Prefix = r.Hash, r.RefreshHash, r.Prefix
			ae, re := r.AccessExpires, r.RefreshExpires
			t.AccessExpiresAt, t.ExpiresAt = &ae, &re
			return nil
		}
	}
	return apitoken.ErrTokenNotFound
}

// FindActiveOfOthers mirrors the Mongo storage.
func (m *MemStore) FindActiveOfOthers(ctx context.Context, me string) ([]*model.Token, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*model.Token
	for _, t := range m.Tokens {
		if ofOther(ctx, t, me) && t.RevokedAt == nil {
			out = append(out, t)
		}
	}
	return out, nil
}

// RevokeOfOther mirrors the Mongo storage.
func (m *MemStore) RevokeOfOther(ctx context.Context, id bson.ObjectID, me string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.Tokens[id]
	if !ok || !ofOther(ctx, t, me) || t.RevokedAt != nil {
		return apitoken.ErrTokenNotFound
	}
	t.RevokedAt = &at
	return nil
}

// IsRevokedOfOther mirrors the Mongo storage.
func (m *MemStore) IsRevokedOfOther(ctx context.Context, id bson.ObjectID, me string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.Tokens[id]
	return ok && ofOther(ctx, t, me) && t.RevokedAt != nil, nil
}

func ofOther(ctx context.Context, t *model.Token, me string) bool {
	return t.TenantID == tenant.MustGet(ctx) && t.UserID != "" && t.UserID != me && !t.IsRun() && t.Purpose != apitoken.PurposeAssistant
}
