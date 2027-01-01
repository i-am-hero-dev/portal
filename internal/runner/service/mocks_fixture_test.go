package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	agentmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/entitlements"
	runmocks "iamhero.dev/internal/runner/mocks"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	tagmocks "iamhero.dev/internal/runner/tags/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// availableTasks answers that every task is a next action.
func availableTasks(t *testing.T) *svcmocks.Availability {
	t.Helper()
	m := svcmocks.NewAvailability(t)
	m.EXPECT().Available(mock.Anything, mock.Anything).Return(true, nil).Maybe()
	return m
}

// quietWorkflows accepts every start and signal.
func quietWorkflows(t *testing.T) *runmocks.Workflows {
	t.Helper()
	m := runmocks.NewWorkflows(t)
	m.EXPECT().StartRun(mock.Anything, mock.Anything).Return(nil).Maybe()
	m.EXPECT().Signal(mock.Anything, mock.Anything).Return(nil).Maybe()
	return m
}

// givenTasks gives the task, whatever id is asked for.
func givenTasks(t *testing.T, task *taskmodel.Task) *svcmocks.Tasks {
	t.Helper()
	m := svcmocks.NewTasks(t)
	m.EXPECT().GetByID(mock.Anything, mock.Anything).Return(task, nil).Maybe()
	return m
}

// projectRoutes are the rules of the project.
func projectRoutes(t *testing.T, projectID bson.ObjectID, list ...agentmodel.Route) *tagmocks.RouteLister {
	t.Helper()
	m := tagmocks.NewRouteLister(t)
	m.EXPECT().ListRoutes(mock.Anything, projectID.Hex()).Return(&agentevent.RouteList{Routes: list}, nil).Maybe()
	return m
}

// repoDefault is the default repo of the project.
func repoDefault(t *testing.T, projectID bson.ObjectID, repo string, err error) *svcmocks.RepoDefaults {
	t.Helper()
	m := svcmocks.NewRepoDefaults(t)
	m.EXPECT().DefaultRepo(mock.Anything, projectID).Return(repo, err).Maybe()
	return m
}

// pipelineDefault is the default pipeline of the project.
func pipelineDefault(t *testing.T, name string, err error) *svcmocks.PipelineDefaults {
	t.Helper()
	m := svcmocks.NewPipelineDefaults(t)
	m.EXPECT().DefaultPipeline(mock.Anything, mock.Anything).Return(name, err).Maybe()
	return m
}

// dayPlan counts the runs taken from the day's allowance and given back.
type dayPlan struct {
	mock         *svcmocks.RunAllowance
	refuse       error
	taken, given int
}

func newDayPlan(t *testing.T) *dayPlan {
	t.Helper()
	p := &dayPlan{mock: svcmocks.NewRunAllowance(t)}
	p.mock.EXPECT().Reserve(mock.Anything, entitlements.QuotaAgentRuns).RunAndReturn(
		func(context.Context, entitlements.Quota) (func(context.Context), error) {
			if p.refuse != nil {
				return nil, p.refuse
			}
			p.taken++
			return func(context.Context) { p.given++ }, nil
		}).Maybe()
	return p
}
