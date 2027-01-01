//go:build integration

package service_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/mocks"
	"iamhero.dev/pkg/tenant"
)

type readMocks struct {
	*mocks.Reads
	*mocks.ReadBatch
}

// newReadMocks keeps the repo file cache of one test in memory, guarded as the storage is.
func newReadMocks(t *testing.T) readMocks {
	var mu sync.Mutex
	rows := map[rowKey]*tasktier.RepoRead{}
	m := readMocks{mocks.NewReads(t), mocks.NewReadBatch(t)}
	key := func(ctx context.Context, id bson.ObjectID) rowKey { return rowKey{tenant.Get(ctx), id} }
	on := m.Reads.EXPECT()
	on.Get(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) (*tasktier.RepoRead, error) {
		count(ctx)
		mu.Lock()
		defer mu.Unlock()
		if row := rows[key(ctx, id)]; row != nil {
			return clone(t, row), nil
		}
		return nil, tasktier.ErrNotFound
	}).Maybe()
	on.Replace(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, old, r *tasktier.RepoRead) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		k := rowKey{r.TenantID, r.ProjectID} // as stored: a row without its tenant is never found
		cur := rows[k]
		switch {
		case old == nil && cur != nil:
			return false, nil
		case old != nil && (cur == nil || !cur.CheckedAt.Equal(old.CheckedAt) || cur.PushedSHA != old.PushedSHA):
			return false, nil
		}
		rows[k] = clone(t, r)
		return true, nil
	}).Maybe()
	on.MarkPushed(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, repo, sha string, at time.Time) error {
		mu.Lock()
		defer mu.Unlock()
		for _, row := range rows {
			if row.Repo == repo {
				row.PushedSHA, row.PushedAt = sha, at
			}
		}
		return nil
	}).Maybe()
	m.ReadBatch.EXPECT().GetMany(mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]*tasktier.RepoRead, error) {
			count(ctx)
			mu.Lock()
			defer mu.Unlock()
			out := map[bson.ObjectID]*tasktier.RepoRead{}
			for _, id := range ids {
				if row := rows[key(ctx, id)]; row != nil {
					out[id] = clone(t, row)
				}
			}
			return out, nil
		}).Maybe()
	return m
}
