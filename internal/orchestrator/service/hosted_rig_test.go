package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
	"iamhero.dev/internal/runner"
	runnermocks "iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	runnersvc "iamhero.dev/internal/runner/service"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// orch is the run domain around an orchestrator, on mocks: alice's machines, the
// project's default and one task, DEMO-1.
type orch struct {
	t        *testing.T
	ctx      context.Context
	store    *runnermocks.RunStorage
	flows    *runnermocks.Workflows
	tasks    *taskmocks.Service
	task     *taskmodel.Task
	machines []*model.Runner
	def      *model.RunDefault
	hosts    runnersvc.Hosts
	unspent  int // uses of the day given back
}

func hostingMachine(name string) *model.Runner {
	seen := utc.Now()
	return &model.Runner{ID: bson.NewObjectID(), TenantID: "alice", OwnerID: "alice", Name: name, LastSeenAt: &seen, Status: model.Status{
		Modes: []string{model.ModeAuto}, Pipelines: []string{model.SessionPipeline}, Orchestrates: true,
	}}
}

func newOrch(t *testing.T) *orch {
	o := &orch{
		t: t, ctx: actor.WithOwner(tenant.Set(context.Background(), "alice"), "alice"), store: runnermocks.NewRunStorage(t), flows: runnermocks.NewWorkflows(t),
		tasks: taskmocks.NewService(t), machines: []*model.Runner{hostingMachine("studio")},
		task: &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "DEMO-1", Title: "Do DEMO-1", Status: taskmodel.StatusTodo, Tags: []taskmodel.TagPair{{Key: "agent"}}},
	}
	runners, defaults := svcmocks.NewMachines(t), svcmocks.NewMachineDefaults(t)
	runners.EXPECT().FindActive(mock.Anything).RunAndReturn(func(context.Context) ([]*model.Runner, error) { return o.machines, nil }).Maybe()
	defaults.EXPECT().ForProject(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, bson.ObjectID) (*model.RunDefault, error) { return o.def, nil }).Maybe()
	o.tasks.EXPECT().GetByID(mock.Anything, mock.Anything).Return(o.task, nil).Maybe()
	o.hosts = runnersvc.Hosts{Runners: runners, Defaults: defaults}
	return o
}

// own starts orchestrators. Its allowance takes one use and counts what is given back.
func (o *orch) own() *runnersvc.OrchestratorRuns {
	plan := svcmocks.NewRunAllowance(o.t)
	plan.EXPECT().Reserve(mock.Anything, mock.Anything).Return(func(context.Context) { o.unspent++ }, nil).Maybe()
	return &runnersvc.OrchestratorRuns{Runs: o.store, Hosts: o.hosts, Ticks: svcmocks.NewRunTicks(o.t), Workflows: o.flows, Plan: plan, Log: zap.NewNop(), Now: utc.Now}
}

func (o *orch) start() *runner.OrchestratorStart {
	return &runner.OrchestratorStart{ID: bson.NewObjectID(), ProjectID: o.task.ProjectID, ProjectKey: "DEMO", Goal: o.task, Slot: "orchestrator-1", Rules: "the rules", Prompt: "what woke it"}
}

// runs is the run service on the same mocks.
func (o *orch) runs() *runnersvc.Runs {
	available := svcmocks.NewRunAvailability(o.t)
	available.EXPECT().Available(mock.Anything, mock.Anything).Return(true, nil).Maybe()
	s, err := runnersvc.NewRuns(runnersvc.RunConfig{Runs: o.store, Tasks: o.tasks, Available: available, Workflows: o.flows, Log: zap.NewNop()})
	require.NoError(o.t, err)
	return s
}

// orchestratorRun is a queued run of the orchestrator of the task's project.
func (o *orch) orchestratorRun() *model.Run {
	return &model.Run{
		ID: bson.NewObjectID(), TenantID: "alice", OwnerID: "alice", TaskID: o.task.ID, TaskKey: o.task.Key, Mode: model.ModeAuto, Pipeline: model.SessionPipeline,
		State: model.RunQueued, Orchestration: model.Orchestration{Slot: "orchestrator-1", Orchestrator: &model.OrchestratorJob{ProjectID: o.task.ProjectID, ProjectKey: "DEMO"}},
	}
}
