package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	runmocks "iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The pipeline of a run: the owner's pipeline: tag, else the project's
// default, else the built-in auto@v1.
func TestRuns_Queue_PipelineOrder(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	owner := func(v string) ([]taskmodel.TagPair, []taskmodel.TagChange) {
		return []taskmodel.TagPair{{Key: "pipeline", Value: v}}, []taskmodel.TagChange{{Key: "pipeline", Value: v, By: "you", At: utc.Now()}}
	}
	tests := []struct {
		name    string
		tag     string // owner's pipeline: tag, "" = none
		status  string
		def     string
		defErr  error
		want    string
		wantErr string
	}{
		{name: "no tag, no project default: built in", want: "auto@v1"},
		{name: "no tag, project default review@v1", def: "review@v1", want: "review@v1"},
		{name: "the owner's tag wins over the project default", tag: "auto@v1", def: "review@v1", want: "auto@v1"},
		{name: "the owner's tag wins when no default", tag: "review@v1", want: "review@v1"},
		{name: "a task in review is still checked, not given the project default", status: taskmodel.StatusReview, def: "review@v1", want: "check@v1"},
		{name: "a database error is an error, not the built-in pipeline", defErr: errors.New("mongo is down"), wantErr: "mongo is down"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, store, task := queueEnv(t, []taskmodel.TagPair{agentTag}, fixedDefault{})
			if tt.tag != "" {
				tags, hist := owner(tt.tag)
				task.Tags = append(task.Tags, tags...)
				task.TagHistory = hist
			}
			task.Status = tt.status
			s.SetPipelineDefaults(pipelineDefault(t, tt.def, tt.defErr))
			r, err := s.queue(ctx, task.ID.Hex(), model.ModeAuto, func(*model.Run) {})
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.Empty(t, store.created)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, r.Pipeline)
			require.Equal(t, tt.want, store.created[0].Pipeline, "what was stored")
		})
	}
}

// Hands-on and test runs have no pipeline, so the project default does not touch them.
func TestRuns_Queue_PipelineDefaultIgnoredByOtherModes(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	s, _, task := queueEnv(t, []taskmodel.TagPair{agentTag}, fixedDefault{})
	s.SetPipelineDefaults(pipelineDefault(t, "review@v1", nil))
	r, err := s.queue(ctx, task.ID.Hex(), model.ModeHandsOn, func(*model.Run) {})
	require.NoError(t, err)
	require.Empty(t, r.Pipeline)
}

// A pipeline named at the start decides over the tag, also over one that an
// agent set and that would refuse the run, and over the project's default.
func TestRuns_StartPipeline(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	s, store, task := queueEnv(t, []taskmodel.TagPair{agentTag, {Key: "pipeline", Value: "review@v1"}}, fixedDefault{})
	task.TagHistory = []taskmodel.TagChange{{Key: "pipeline", Value: "review@v1", By: "an agent", At: utc.Now()}}
	s.SetPipelineDefaults(pipelineDefault(t, "auto@v1", nil))
	danger := newDanger(t, dangerPolicy{on: true})
	s.danger = danger.mock

	_, err := s.StartAuto(ctx, task.ID.Hex())
	require.ErrorContains(t, err, "tag it yourself", "the tag of an agent still does not count")
	_, err = s.StartPipeline(ctx, task.ID.Hex(), nil, "Codex")
	require.Equal(t, 422, errx.HTTPStatus(err))
	task.Status = taskmodel.StatusReview
	_, err = s.StartPipeline(ctx, task.ID.Hex(), nil, "auto@v1")
	require.Equal(t, 409, errx.HTTPStatus(err), "finished work is only checked")
	task.Status = taskmodel.StatusTodo
	require.Empty(t, store.created)

	pin := bson.NewObjectID()
	_, err = s.StartPipeline(ctx, task.ID.Hex(), &pin, model.CodexPipeline)
	require.NoError(t, err)
	require.Len(t, store.created, 1)
	require.Equal(t, model.CodexPipeline, store.created[0].Pipeline)
	require.Equal(t, model.ModeAuto, store.created[0].Mode)
	require.Equal(t, &pin, store.created[0].PinnedRunnerID)
	require.False(t, store.created[0].Danger, "Codex cannot have the mode: it asks")
	require.Len(t, danger.used, 1, "a start without the project's danger mode is recorded")

	task.Status = taskmodel.StatusReview
	r, err := s.StartPipeline(ctx, task.ID.Hex(), nil, "check@v1")
	require.NoError(t, err)
	require.Equal(t, "check@v1", r.Pipeline)
}

// A token starts a hosted session as the owner set the project: without
// questions, or with them.
func TestRuns_StartPipeline_FollowsTheProjectsDangerMode(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	for _, on := range []bool{true, false} {
		s, store, task := queueEnv(t, []taskmodel.TagPair{agentTag}, fixedDefault{})
		danger := newDanger(t, dangerPolicy{on: on})
		s.danger = danger.mock
		_, err := s.StartPipeline(ctx, task.ID.Hex(), nil, model.SessionPipeline)
		require.NoError(t, err)
		require.Equal(t, on, store.created[0].Danger)
		if !on {
			require.Empty(t, store.created[0].ApprovalLog)
			require.Empty(t, danger.used)
			continue
		}
		require.Len(t, store.created[0].ApprovalLog, 1, "one line under Decisions")
		require.Equal(t, "project default", store.created[0].ApprovalLog[0].Rule)
		require.Len(t, danger.used, 1, "it is in the audit log")
	}
}

// oneHost is the one computer of the person, which hosts sessions, without project defaults.
func oneHost(t *testing.T) Hosts {
	t.Helper()
	rn := &model.Runner{ID: bson.NewObjectID(), Name: "studio", Status: model.Status{Pipelines: []string{model.SessionPipeline}}}
	runners, defaults := runmocks.NewStorage(t), svcmocks.NewDefaultStore(t)
	runners.EXPECT().FindActive(mock.Anything).Return([]*model.Runner{rn}, nil).Maybe()
	defaults.EXPECT().ForProject(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	return Hosts{Runners: runners, Defaults: defaults}
}

// So does the run that an orchestrator starts.
func TestStartExecutor_FollowsTheProjectsDangerMode(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	for _, on := range []bool{true, false} {
		s, store, task := queueEnv(t, []taskmodel.TagPair{agentTag}, fixedDefault{})
		s.danger = newDanger(t, dangerPolicy{on: on}).mock
		x := ExecutorRuns{Runs: s, Hosts: oneHost(t)}
		require.NoError(t, x.StartExecutor(ctx, &runner.ExecutorStart{ID: bson.NewObjectID(), Task: task, Slot: "DEMO/1"}))
		require.Equal(t, on, store.created[0].Danger)
		require.Equal(t, model.SessionPipeline, store.created[0].Pipeline)
	}
}

// An orchestrator cannot add the tag, so it is told what it can do.
func TestStartExecutor_WithoutTheAgentTag(t *testing.T) {
	s, store, task := queueEnv(t, nil, fixedDefault{})
	x := ExecutorRuns{Runs: s, Hosts: oneHost(t)}
	err := x.StartExecutor(tenant.Set(context.Background(), "alice"), &runner.ExecutorStart{ID: bson.NewObjectID(), Task: task, Slot: "DEMO/1"})
	require.ErrorContains(t, err, "give it the task with assign_task")
	require.Empty(t, store.created)
}

// The caller decides last: a refusal then leaves no run and takes nothing from the
// allowance. A run it allows is recorded by the caller, one of the owner here.
func TestQueue_AskedLastAndRecorded(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	s, store, task := queueEnv(t, []taskmodel.TagPair{agentTag}, fixedDefault{})
	var began []bson.ObjectID // the tasks a run was recorded on
	first := svcmocks.NewFirstWork(t)
	first.EXPECT().HandedOut(mock.Anything, task.ID, mock.Anything).RunAndReturn(func(_ context.Context, id bson.ObjectID, _ *taskmodel.ReadingSkip) error {
		began = append(began, id)
		return nil
	})
	s.SetFirstWork(first)
	x := ExecutorRuns{Runs: s, Hosts: oneHost(t)}
	start := &runner.ExecutorStart{ID: bson.NewObjectID(), Task: task, Slot: "DEMO/1", May: func(context.Context) error { return errors.New("the text changed") }}
	require.ErrorContains(t, x.StartExecutor(ctx, start), "the text changed")
	require.Empty(t, store.created)
	start.May = func(context.Context) error { return nil }
	require.NoError(t, x.StartExecutor(ctx, start))
	require.Len(t, store.created, 1)
	require.Empty(t, began)
	_, err := s.StartTest(ctx, task.ID.Hex())
	require.NoError(t, err)
	require.Empty(t, began, "a test run is no work")
	_, err = s.StartHandsOn(ctx, task.ID.Hex())
	require.NoError(t, err)
	require.Equal(t, []bson.ObjectID{task.ID}, began)
}
