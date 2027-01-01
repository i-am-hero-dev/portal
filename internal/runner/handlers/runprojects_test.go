package handlers_test

import (
	"context"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/runner/model"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
)

// projectList is the projects of a tenant.
func projectList(t *testing.T, list ...*projectmodel.Project) *svcmocks.Projects {
	t.Helper()
	m := svcmocks.NewProjects(t)
	m.EXPECT().List(anything).Return(list, nil).Maybe()
	return m
}

func oneProject(t *testing.T, p *projectmodel.Project) *svcmocks.Projects {
	t.Helper()
	return projectList(t, p)
}

var twoIDs = [2]bson.ObjectID{bson.NewObjectID(), bson.NewObjectID()}

func twoProjects(t *testing.T) *svcmocks.Projects {
	t.Helper()
	return projectList(t, &projectmodel.Project{ID: twoIDs[0], Key: "ACME"}, &projectmodel.Project{ID: twoIDs[1], Key: "DEMO"})
}

// runnerList resolves late, as lateTasks does.
func runnerList(t *testing.T, e **env) *svcmocks.OwnRunners {
	t.Helper()
	m := svcmocks.NewOwnRunners(t)
	m.EXPECT().List(anything).RunAndReturn(func(ctx context.Context) ([]*model.Runner, error) {
		return (*e).store.FindByTenant(ctx)
	}).Maybe()
	return m
}
