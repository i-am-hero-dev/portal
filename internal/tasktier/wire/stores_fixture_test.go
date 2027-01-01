//go:build integration

package wire

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	agentmodel "iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/tasktier/wire/mocks"
	"iamhero.dev/pkg/tenant"
)

// stores keeps the run defaults and routes of every tenant behind the two mocks.
type stores struct {
	rows     *mocks.DefaultRows
	routes   *mocks.TenantRoutes
	defaults map[string]map[bson.ObjectID]string
	all      []agentmodel.Route
}

func newStores(t *testing.T) *stores {
	s := &stores{rows: mocks.NewDefaultRows(t), routes: mocks.NewTenantRoutes(t), defaults: map[string]map[bson.ObjectID]string{}}
	s.rows.EXPECT().ForProject(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) (*runnermodel.RunDefault, error) {
		if repo, ok := s.defaults[tenant.Get(ctx)][id]; ok {
			return &runnermodel.RunDefault{ProjectID: id, DefaultRepo: repo}, nil
		}
		return nil, runnerstore.ErrNoRunDefault
	}).Maybe()
	s.rows.EXPECT().ForProjects(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]*runnermodel.RunDefault, error) {
		out := map[bson.ObjectID]*runnermodel.RunDefault{}
		for _, id := range ids {
			if repo, ok := s.defaults[tenant.Get(ctx)][id]; ok {
				out[id] = &runnermodel.RunDefault{ProjectID: id, DefaultRepo: repo}
			}
		}
		return out, nil
	}).Maybe()
	s.routes.EXPECT().ListRoutes(mock.Anything).RunAndReturn(func(ctx context.Context) ([]agentmodel.Route, error) {
		var out []agentmodel.Route
		for i := range s.all {
			if s.all[i].TenantID == tenant.Get(ctx) {
				out = append(out, s.all[i])
			}
		}
		return out, nil
	}).Maybe()
	return s
}

func (s *stores) addRoute(ctx context.Context, projectID bson.ObjectID, pattern, status string) {
	s.all = append(s.all, agentmodel.Route{TenantID: tenant.Get(ctx), ProjectID: projectID, Kind: agentmodel.RouteGitRemote, Pattern: pattern, Status: status})
}

func (s *stores) setDefault(ctx context.Context, projectID bson.ObjectID, repo string) {
	id := tenant.Get(ctx)
	if s.defaults[id] == nil {
		s.defaults[id] = map[bson.ObjectID]string{}
	}
	s.defaults[id][projectID] = repo
}

func (s *stores) repos() projectRepos { return newProjectRepos(s.rows, s.routes) }
