package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/runner/model"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// ownRunners lists the person's computers, or fails.
func ownRunners(t *testing.T, err error, list ...*model.Runner) *svcmocks.OwnRunners {
	t.Helper()
	m := svcmocks.NewOwnRunners(t)
	m.EXPECT().List(mock.Anything).Return(list, err).Maybe()
	return m
}

// projectList lists the one project of the tenant.
func projectList(t *testing.T, p *projectmodel.Project) *svcmocks.Projects {
	t.Helper()
	m := svcmocks.NewProjects(t)
	m.EXPECT().List(mock.Anything).Return([]*projectmodel.Project{p}, nil).Maybe()
	return m
}

// The refusals below happen before the store is touched, so a nil store is fine.
func TestRunDefaults_Set_RefusesTheMachineBeforeSaving(t *testing.T) {
	linux := &model.Runner{ID: bson.NewObjectID(), Status: model.Status{Modes: []string{model.ModeTest, model.ModeHandsOn}}}
	ctx := tenant.Set(context.Background(), "alice")
	proj := projectList(t, &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"})

	d := NewRunDefaults(nil, proj, nil, ownRunners(t, nil, linux))
	err := d.Set(ctx, &DefaultsInput{ProjectKey: "HERO", Mode: model.ModeAuto, RunnerID: linux.ID.Hex()})
	require.Error(t, err)
	require.Equal(t, 422, errx.HTTPStatus(err))
	require.Contains(t, err.Error(), "cannot do auto runs")

	boom := errors.New("mongo is down")
	d = NewRunDefaults(nil, proj, nil, ownRunners(t, boom))
	err = d.Set(ctx, &DefaultsInput{ProjectKey: "HERO", Mode: model.ModeAuto, RunnerID: linux.ID.Hex()})
	require.ErrorIs(t, err, boom, "a database error is not 'not your runner'")
}

// A pipeline that is not a name@vN is refused before anything is saved.
func TestRunDefaults_Set_RefusesABadPipeline(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	proj := projectList(t, &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"})
	d := NewRunDefaults(nil, proj, nil, ownRunners(t, nil))
	for _, bad := range []string{"review", "Review@", "a b@v1", "review@v1; rm", "../x@v1"} {
		err := d.Set(ctx, &DefaultsInput{ProjectKey: "HERO", Mode: model.ModeAuto, Pipeline: bad})
		require.Error(t, err, bad)
		require.Equal(t, 422, errx.HTTPStatus(err), bad)
	}
}

// A pipeline that only iamhero starts is not saved for a project, however it is written.
func TestRunDefaults_OnlyByHubIsNotSaved(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	proj := projectList(t, &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO"})
	d := NewRunDefaults(nil, proj, nil, ownRunners(t, nil))
	for _, p := range []string{model.RepairPipeline, " Repair@V1 "} {
		err := d.Set(ctx, &DefaultsInput{ProjectKey: "DEMO", Mode: model.ModeAuto, Pipeline: p})
		require.ErrorIs(t, err, errOnlyByHub, p)
	}
}
