//go:build integration

package tierrefresh_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
	tiermocks "iamhero.dev/internal/tasktier/mocks"
	"iamhero.dev/pkg/tenant"
)

// rowKey names the one row of a tenant's project.
type rowKey struct {
	tenant  string
	project bson.ObjectID
}

// tierStores keeps what the tier service stores; the conditions of the real
// stores are tested in tasktier/storage.
type tierStores struct {
	mu    sync.Mutex // the fake GitHub pushes from its own goroutine
	reads map[rowKey]tasktier.RepoRead
	rows  map[rowKey]tasktier.ProjectRow
	users map[string]tasktier.Set
}

// copied goes through BSON, so a caller never shares memory with the store.
func copied[T any](t *testing.T, v T) *T {
	raw, err := bson.Marshal(v)
	require.NoError(t, err)
	out := new(T)
	require.NoError(t, bson.Unmarshal(raw, out))
	return out
}

func newTierStores() *tierStores {
	return &tierStores{reads: map[rowKey]tasktier.RepoRead{}, rows: map[rowKey]tasktier.ProjectRow{}, users: map[string]tasktier.Set{}}
}

// change edits every stored read, as a clock that moved would.
func (s *tierStores) change(edit func(r *tasktier.RepoRead)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, r := range s.reads {
		edit(&r)
		s.reads[k] = r
	}
}

func (s *tierStores) readsMock(t *testing.T) *tiermocks.Reads {
	m := tiermocks.NewReads(t)
	m.EXPECT().Get(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) (*tasktier.RepoRead, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		r, ok := s.reads[rowKey{tenant.Get(ctx), id}]
		if !ok {
			return nil, tasktier.ErrNotFound
		}
		return copied(t, r), nil
	}).Maybe()
	m.EXPECT().Replace(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, old, r *tasktier.RepoRead) (bool, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		k := rowKey{r.TenantID, r.ProjectID} // as stored: a row without its tenant is never found
		cur, ok := s.reads[k]
		if ok != (old != nil) || ok && (!cur.CheckedAt.Equal(old.CheckedAt) || cur.PushedSHA != old.PushedSHA) {
			return false, nil
		}
		s.reads[k] = *copied(t, *r)
		return true, nil
	}).Maybe()
	m.EXPECT().MarkPushed(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, repo, sha string, at time.Time) error {
		s.change(func(r *tasktier.RepoRead) {
			if r.Repo == repo {
				r.PushedSHA, r.PushedAt = sha, at
			}
		})
		return nil
	}).Maybe()
	return m
}

func (s *tierStores) setsMock(t *testing.T) *tiermocks.Sets {
	m := tiermocks.NewSets(t)
	m.EXPECT().Project(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) (*tasktier.ProjectRow, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		row, ok := s.rows[rowKey{tenant.Get(ctx), id}]
		if !ok {
			return nil, tasktier.ErrNotFound
		}
		return copied(t, row), nil
	}).Maybe()
	m.EXPECT().SetGates(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID, on bool) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		k := rowKey{tenant.Get(ctx), id}
		row := s.rows[k]
		row.TenantID, row.ProjectID, row.Gates = k.tenant, id, on
		s.rows[k] = row
		return nil
	}).Maybe()
	m.EXPECT().User(mock.Anything).RunAndReturn(func(ctx context.Context) (*tasktier.UserRow, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		set, ok := s.users[tenant.Get(ctx)]
		if !ok {
			return nil, tasktier.ErrNotFound
		}
		return &tasktier.UserRow{TenantID: tenant.Get(ctx), Tiers: set.Clone()}, nil
	}).Maybe()
	m.EXPECT().CreateUserIfAbsent(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, set tasktier.Set) (*tasktier.UserRow, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, ok := s.users[tenant.Get(ctx)]; !ok {
			s.users[tenant.Get(ctx)] = set.Clone()
		}
		return &tasktier.UserRow{TenantID: tenant.Get(ctx), Tiers: s.users[tenant.Get(ctx)].Clone()}, nil
	}).Maybe()
	return m
}
