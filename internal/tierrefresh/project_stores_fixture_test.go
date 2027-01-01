//go:build integration

package tierrefresh_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmocks "iamhero.dev/internal/agentevent/mocks"
	agentmodel "iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	runnermocks "iamhero.dev/internal/runner/service/mocks"
	runnerstore "iamhero.dev/internal/runner/storage"
	wiremocks "iamhero.dev/internal/tasktier/wire/mocks"
	"iamhero.dev/pkg/tenant"
)

// projectStores keeps the routes and run defaults of every tenant.
type projectStores struct {
	routes   []agentmodel.Route
	defaults map[rowKey]runnermodel.RunDefault
}

func newProjectStores() *projectStores {
	return &projectStores{defaults: map[rowKey]runnermodel.RunDefault{}}
}

func (s *projectStores) insert(ctx context.Context, r *agentmodel.Route) {
	r.TenantID = tenant.Get(ctx)
	s.routes = append(s.routes, *r)
}

// list is the tenant's routes, oldest first.
func (s *projectStores) list(ctx context.Context) []agentmodel.Route {
	return slices.DeleteFunc(slices.Clone(s.routes), func(r agentmodel.Route) bool { return r.TenantID != tenant.Get(ctx) })
}

func (s *projectStores) row(ctx context.Context, id bson.ObjectID) (*runnermodel.RunDefault, error) {
	d, ok := s.defaults[rowKey{tenant.Get(ctx), id}]
	if !ok {
		return nil, runnerstore.ErrNoRunDefault
	}
	return &d, nil
}

// find is the place of the tenant's rule of that project, -1 when there is none.
func (s *projectStores) find(ctx context.Context, projectID, id bson.ObjectID) int {
	return slices.IndexFunc(s.routes, func(r agentmodel.Route) bool {
		return r.ID == id && r.ProjectID == projectID && r.TenantID == tenant.Get(ctx)
	})
}

// wire returns what the repo rule reads.
func (s *projectStores) wire(t *testing.T) (*wiremocks.DefaultRows, *wiremocks.TenantRoutes) {
	rows, routes := wiremocks.NewDefaultRows(t), wiremocks.NewTenantRoutes(t)
	rows.EXPECT().ForProject(mock.Anything, mock.Anything).RunAndReturn(s.row).Maybe()
	rows.EXPECT().ForProjects(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]*runnermodel.RunDefault, error) {
		out := map[bson.ObjectID]*runnermodel.RunDefault{}
		for _, id := range ids {
			if d, err := s.row(ctx, id); err == nil {
				out[id] = d
			}
		}
		return out, nil
	}).Maybe()
	routes.EXPECT().ListRoutes(mock.Anything).RunAndReturn(func(ctx context.Context) ([]agentmodel.Route, error) {
		return s.list(ctx), nil
	}).Maybe()
	return rows, routes
}

// routeStorage is what the route service reads and writes; no event is stored.
func (s *projectStores) routeStorage(t *testing.T) *eventmocks.RouteStorage {
	m := eventmocks.NewRouteStorage(t)
	m.EXPECT().ListRoutes(mock.Anything).RunAndReturn(func(ctx context.Context) ([]agentmodel.Route, error) {
		return s.list(ctx), nil
	}).Maybe()
	m.EXPECT().InsertRoute(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, r *agentmodel.Route) error {
		s.insert(ctx, r)
		return nil
	}).Maybe()
	m.EXPECT().ConfirmRoute(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, pid, id bson.ObjectID) (*agentmodel.Route, error) {
		i := s.find(ctx, pid, id)
		if i < 0 || !s.routes[i].IsPending() {
			return nil, agentevent.ErrRouteNotFound
		}
		s.routes[i].Status = ""
		out := s.routes[i]
		return &out, nil
	}).Maybe()
	m.EXPECT().DeleteRoute(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, pid, id bson.ObjectID) error {
		i := s.find(ctx, pid, id)
		if i < 0 {
			return agentevent.ErrRouteNotFound
		}
		s.routes = slices.Delete(s.routes, i, i+1)
		return nil
	}).Maybe()
	m.EXPECT().CountProjectEvents(mock.Anything, mock.Anything).Return(0, nil).Maybe()
	m.EXPECT().UnroutedEvents(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	return m
}

// defaultStore is what the run defaults service reads and writes.
func (s *projectStores) defaultStore(t *testing.T) *runnermocks.DefaultStore {
	m := runnermocks.NewDefaultStore(t)
	m.EXPECT().ForProject(mock.Anything, mock.Anything).RunAndReturn(s.row).Maybe()
	m.EXPECT().List(mock.Anything).RunAndReturn(func(ctx context.Context) ([]*runnermodel.RunDefault, error) {
		var out []*runnermodel.RunDefault
		for k := range s.defaults {
			if k.tenant == tenant.Get(ctx) {
				d := s.defaults[k]
				out = append(out, &d)
			}
		}
		return out, nil
	}).Maybe()
	m.EXPECT().Replace(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, d, _ *runnermodel.RunDefault) error {
		s.defaults[rowKey{tenant.Get(ctx), d.ProjectID}] = *d
		return nil
	}).Maybe()
	m.EXPECT().Delete(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, old *runnermodel.RunDefault) error {
		delete(s.defaults, rowKey{tenant.Get(ctx), old.ProjectID})
		return nil
	}).Maybe()
	return m
}
