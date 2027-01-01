package service_test

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/runner/model"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/tenant"
)

// defaultBook holds one tenant's run defaults in memory behind a mock of their
// store. That a write holds only over the row as it was read is the database's
// part, tested in the storage package.
type defaultBook struct {
	store *svcmocks.DefaultStore
	rows  map[bson.ObjectID]*model.RunDefault
	// afterRead is called once, after ForProject has read its row.
	afterRead func()
}

func newDefaultBook(t *testing.T) *defaultBook {
	t.Helper()
	b := &defaultBook{store: svcmocks.NewDefaultStore(t), rows: map[bson.ObjectID]*model.RunDefault{}}
	e := b.store.EXPECT()
	e.ForProject(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) (*model.RunDefault, error) {
		var read *model.RunDefault
		if r := b.rows[id]; r != nil && r.TenantID == tenant.Get(ctx) {
			read = deepCopy(t, r)
		}
		if f := b.afterRead; f != nil {
			b.afterRead = nil
			f()
		}
		if read == nil {
			return nil, storage.ErrNoRunDefault
		}
		return read, nil
	}).Maybe()
	e.List(mock.Anything).RunAndReturn(func(ctx context.Context) ([]*model.RunDefault, error) {
		out := []*model.RunDefault{}
		for _, r := range slices.SortedFunc(maps.Values(b.rows), func(x, y *model.RunDefault) int { return cmp.Compare(x.ProjectKey, y.ProjectKey) }) {
			if r.TenantID == tenant.MustGet(ctx) {
				out = append(out, deepCopy(t, r))
			}
		}
		return out, nil
	}).Maybe()
	e.Replace(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, d, old *model.RunDefault) error {
		require.Equal(t, tenant.MustGet(ctx), d.TenantID, "a row without its tenant is never read again")
		if !b.unchanged(cmp.Or(old, d).ProjectID, old) {
			return storage.ErrDefaultChanged
		}
		d.Rev = bson.NewObjectID()
		b.rows[d.ProjectID] = deepCopy(t, d)
		return nil
	}).Maybe()
	e.Delete(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, old *model.RunDefault) error {
		require.Equal(t, tenant.MustGet(ctx), old.TenantID)
		if !b.unchanged(old.ProjectID, old) {
			return storage.ErrDefaultChanged
		}
		delete(b.rows, old.ProjectID)
		return nil
	}).Maybe()
	return b
}

func (b *defaultBook) unchanged(id bson.ObjectID, old *model.RunDefault) bool {
	have := b.rows[id]
	if old == nil || have == nil {
		return old == nil && have == nil
	}
	return have.Rev == old.Rev
}

// oneProject lists the one project of the tenant.
func oneProject(t *testing.T, p *projectmodel.Project) *svcmocks.Projects {
	t.Helper()
	m := svcmocks.NewProjects(t)
	m.EXPECT().List(mock.Anything).Return([]*projectmodel.Project{p}, nil).Maybe()
	return m
}
