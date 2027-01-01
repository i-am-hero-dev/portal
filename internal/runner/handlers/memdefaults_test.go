package handlers_test

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/tenant"
)

// inTenant matches the context of a request of that tenant.
func inTenant(id string) any {
	return mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == id })
}

// defaultBook holds one tenant's run defaults behind a mock of their store.
// That a write holds only over the row as it was read is tested in the storage.
type defaultBook struct {
	*svcmocks.DefaultStore
	rows map[bson.ObjectID]*model.RunDefault
}

func newDefaultBook(t *testing.T, tenantID string, projects service.Projects) *defaultBook {
	t.Helper()
	b := &defaultBook{DefaultStore: svcmocks.NewDefaultStore(t), rows: map[bson.ObjectID]*model.RunDefault{}}
	e, ctx := b.EXPECT(), inTenant(tenantID)
	listed := func(id bson.ObjectID) bool {
		ps, err := projects.List(context.Background())
		return err == nil && slices.ContainsFunc(ps, func(p *projectmodel.Project) bool { return p.ID == id })
	}
	project := mock.MatchedBy(listed)
	written := mock.MatchedBy(func(d *model.RunDefault) bool { return d.TenantID == tenantID && listed(d.ProjectID) })
	read := mock.MatchedBy(func(old *model.RunDefault) bool {
		return old == nil || old.TenantID == tenantID && listed(old.ProjectID)
	})
	e.ForProject(ctx, project).RunAndReturn(func(_ context.Context, id bson.ObjectID) (*model.RunDefault, error) {
		if r := b.rows[id]; r != nil {
			return copyRow(t, r), nil
		}
		return nil, storage.ErrNoRunDefault
	}).Maybe()
	e.List(ctx).RunAndReturn(func(context.Context) ([]*model.RunDefault, error) {
		out := []*model.RunDefault{}
		for _, r := range slices.SortedFunc(maps.Values(b.rows), func(x, y *model.RunDefault) int { return cmp.Compare(x.ProjectKey, y.ProjectKey) }) {
			out = append(out, copyRow(t, r))
		}
		return out, nil
	}).Maybe()
	e.Replace(ctx, written, read).RunAndReturn(func(_ context.Context, d, old *model.RunDefault) error {
		if !b.unchanged(cmp.Or(old, d).ProjectID, old) {
			return storage.ErrDefaultChanged
		}
		d.Rev = bson.NewObjectID()
		b.rows[d.ProjectID] = copyRow(t, d)
		return nil
	}).Maybe()
	e.Delete(ctx, read).RunAndReturn(func(_ context.Context, old *model.RunDefault) error {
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

// copyRow is a row the way it comes back from the database.
func copyRow(t *testing.T, r *model.RunDefault) *model.RunDefault {
	raw, err := bson.Marshal(r)
	assert.NoError(t, err)
	out := &model.RunDefault{}
	assert.NoError(t, bson.Unmarshal(raw, out))
	return out
}

// defaultsEnv is runEnv with the run defaults of proj over a book; more runs
// with the service before the routes are registered.
func defaultsEnv(t *testing.T, tenantID string, projects service.Projects, more ...func(*handlers.Handler, *service.RunDefaults)) (*env, *taskBook, *defaultBook, *service.RunDefaults) {
	t.Helper()
	book := newDefaultBook(t, tenantID, projects)
	var tasks *taskBook
	var e *env
	var defaults *service.RunDefaults
	runSetup = []func(*handlers.Handler){func(h *handlers.Handler) {
		defaults = service.NewRunDefaults(book, projects, lateTasks(t, &tasks), runnerList(t, &e))
		h.SetRunDefaults(defaults)
		for _, f := range more {
			f(h, defaults)
		}
	}}
	t.Cleanup(func() { runSetup = nil })
	e, tasks = runEnv(t)
	return e, tasks, book, defaults
}
