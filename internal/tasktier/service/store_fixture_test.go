//go:build integration

package service_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/mocks"
	"iamhero.dev/pkg/tenant"
)

type setMocks struct {
	*mocks.Sets
	*mocks.ProjectRowBatch
}

type rowKey struct {
	tenant  string
	project bson.ObjectID
}

type opsKey struct{}

// withOps counts the storage calls made under the returned context; a batch read is one.
func withOps(ctx context.Context) (context.Context, *atomic.Int64) {
	n := new(atomic.Int64)
	return context.WithValue(ctx, opsKey{}, n), n
}

func count(ctx context.Context) {
	if n, ok := ctx.Value(opsKey{}).(*atomic.Int64); ok {
		n.Add(1)
	}
}

// newSetMocks keeps the users' sets and the projects' rows of one test in memory.
func newSetMocks(t *testing.T) setMocks {
	var mu sync.Mutex
	users := map[string]*tasktier.UserRow{}
	rows := map[rowKey]*tasktier.ProjectRow{}
	m := setMocks{mocks.NewSets(t), mocks.NewProjectRowBatch(t)}
	key := func(ctx context.Context, id bson.ObjectID) rowKey { return rowKey{tenant.Get(ctx), id} }
	// edit changes the project's row, making it first.
	edit := func(ctx context.Context, id bson.ObjectID, change func(*tasktier.ProjectRow)) error {
		mu.Lock()
		defer mu.Unlock()
		row := rows[key(ctx, id)]
		if row == nil {
			row = &tasktier.ProjectRow{TenantID: tenant.Get(ctx), ProjectID: id}
		}
		change(row)
		rows[key(ctx, id)] = clone(t, row)
		return nil
	}
	user := func(ctx context.Context) (*tasktier.UserRow, error) {
		count(ctx)
		mu.Lock()
		defer mu.Unlock()
		if row := users[tenant.Get(ctx)]; row != nil {
			return clone(t, row), nil
		}
		return nil, tasktier.ErrNotFound
	}
	put := func(ctx context.Context, s tasktier.Set, onlyNew bool) *tasktier.UserRow {
		mu.Lock()
		defer mu.Unlock()
		if row := users[tenant.Get(ctx)]; row == nil || !onlyNew {
			users[tenant.Get(ctx)] = clone(t, &tasktier.UserRow{TenantID: tenant.Get(ctx), Tiers: s})
		}
		return clone(t, users[tenant.Get(ctx)])
	}
	on := m.Sets.EXPECT()
	on.User(mock.Anything).RunAndReturn(user).Maybe()
	on.CreateUserIfAbsent(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, s tasktier.Set) (*tasktier.UserRow, error) {
		count(ctx)
		return put(ctx, s, true), nil
	}).Maybe()
	on.PutUser(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, s tasktier.Set) error {
		put(ctx, s, false)
		return nil
	}).Maybe()
	on.Project(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) (*tasktier.ProjectRow, error) {
		count(ctx)
		mu.Lock()
		defer mu.Unlock()
		if row := rows[key(ctx, id)]; row != nil {
			return clone(t, row), nil
		}
		return nil, tasktier.ErrNotFound
	}).Maybe()
	on.PutProjectSet(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID, s tasktier.Set) error {
		return edit(ctx, id, func(r *tasktier.ProjectRow) { r.Tiers = s })
	}).Maybe()
	on.ClearProjectSet(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) error {
		mu.Lock()
		defer mu.Unlock()
		if row := rows[key(ctx, id)]; row != nil {
			row.Tiers = nil
		}
		return nil
	}).Maybe()
	on.SetGates(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID, v bool) error {
		return edit(ctx, id, func(r *tasktier.ProjectRow) { r.Gates = v })
	}).Maybe()
	m.ProjectRowBatch.EXPECT().Projects(mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]*tasktier.ProjectRow, error) {
			count(ctx)
			mu.Lock()
			defer mu.Unlock()
			out := map[bson.ObjectID]*tasktier.ProjectRow{}
			for _, id := range ids {
				if row := rows[key(ctx, id)]; row != nil {
					out[id] = clone(t, row)
				}
			}
			return out, nil
		}).Maybe()
	return m
}
