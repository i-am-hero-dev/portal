package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/runner"
	runmocks "iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func as(person string) context.Context {
	return actor.WithOwner(tenant.Set(context.Background(), "team"), person)
}

func TestRunLogs_Tail_OnlyTheOwnerReadsTheOutput(t *testing.T) {
	r := &model.Run{ID: bson.NewObjectID(), TenantID: "team", OwnerID: "alice", State: model.RunRunning}
	logs := runmocks.NewRunLogStorage(t)
	logs.EXPECT().Get(mock.Anything, "team", r.ID).Return(&model.RunLog{Text: "output of alice"}, nil)
	s := NewRunLogs(logs, oneRunOfTask(t, r), givenTasks(t, &taskmodel.Task{}), runmocks.NewLimiter(t), zap.NewNop())
	run, l, err := s.Tail(as("alice"), r.TaskID)
	require.NoError(t, err)
	require.False(t, run.Others)
	require.Equal(t, "output of alice", l.Text)
	run, l, err = s.Tail(as("bob"), r.TaskID)
	require.NoError(t, err)
	require.True(t, run.Others)
	require.Nil(t, l)
}

func TestScheduleClock_IsPerPerson(t *testing.T) {
	var c scheduleClock
	now := utc.Now()
	require.True(t, c.due(scheduleKey(&model.Runner{TenantID: "team", OwnerID: "alice"}), now))
	require.True(t, c.due(scheduleKey(&model.Runner{TenantID: "team", OwnerID: "bob"}), now))
	require.False(t, c.due(scheduleKey(&model.Runner{TenantID: "team", OwnerID: "bob", Name: "second"}), now))
}

func TestApprove_NamesTheRunsOwner(t *testing.T) {
	tasks := newScheduled(t)
	s := &Runs{scheduled: tasks.mock, timeFn: utc.Now, cfg: RunConfig{Log: zap.NewNop()}}
	s.approve(as("alice"), &model.Run{TenantID: "team", OwnerID: "alice", Mode: model.ModeAuto, Template: "sync"})
	require.Equal(t, []string{"alice"}, tasks.by)
}

func TestScheduledStart_LooksForTheMachinesOfWhoScheduledIt(t *testing.T) {
	var person string
	runners := runmocks.NewStorage(t)
	runners.EXPECT().FindActive(mock.Anything).RunAndReturn(func(ctx context.Context) ([]*model.Runner, error) {
		person = actor.Owner(ctx)
		return nil, errors.New("stop here")
	})
	s := &ScheduledStart{Runners: runners, Now: utc.Now, Log: zap.NewNop()}
	_, err := s.Start(tenant.Set(context.Background(), "team"), &taskmodel.Task{Tags: []taskmodel.TagPair{{Key: "agent"}}}, &runner.ScheduledStartInput{Person: "bob"})
	require.Error(t, err)
	require.Equal(t, "bob", person)
}

func TestAsRunner_ActsForItsOwnerWithoutNamingTheMachine(t *testing.T) {
	op := &GitOperation{TenantID: "team", OwnerID: "alice", RunnerName: "alice-mac", RunnerID: bson.NewObjectID()}
	ctx := AsRunner(tenant.Set(context.Background(), "team"), op.Runner())
	require.Equal(t, "alice", actor.Owner(ctx))
	require.NotContains(t, actor.FromContext(ctx, "").Name, "alice-mac")
	require.NotContains(t, prBody(&model.Run{TaskKey: "DEMO-1"}, op.Runner()), "alice-mac")

	own := &model.Runner{TenantID: "alice", Name: "alice-mac"}
	require.Equal(t, "runner alice-mac", actor.FromContext(AsRunner(tenant.Set(context.Background(), "alice"), own), "").Name)
	require.Contains(t, prBody(&model.Run{TaskKey: "DEMO-1"}, own), "on alice-mac")
}

// usedBy records on whose behalf GitHub tokens are asked for.
type usedBy struct {
	app struct {
		*svcmocks.AppGitHub
		*svcmocks.CachedGitHub
	}
	uses []*ghinstall.Use
}

func newUsedBy(t *testing.T) *usedBy {
	t.Helper()
	u := &usedBy{}
	u.app.AppGitHub, u.app.CachedGitHub = svcmocks.NewAppGitHub(t), svcmocks.NewCachedGitHub(t)
	refuse := func(_ context.Context, use *ghinstall.Use, _, _ string) (string, time.Time, error) {
		u.uses = append(u.uses, use)
		return "", time.Time{}, errors.New("stop here")
	}
	u.app.AppGitHub.EXPECT().RepoToken(mock.Anything, mock.Anything, "acme", "app").RunAndReturn(refuse)
	u.app.AppGitHub.EXPECT().ReadToken(mock.Anything, mock.Anything, "acme", "app").RunAndReturn(refuse)
	u.app.CachedGitHub.EXPECT().CachedToken(mock.Anything, mock.Anything, "acme", "app", mock.Anything).RunAndReturn(
		func(ctx context.Context, use *ghinstall.Use, owner, name string, _ bool) (string, time.Time, error) {
			return refuse(ctx, use, owner, name)
		})
	return u
}

// Every GitHub token of a run is asked for in the name of the machine's owner
// and for the task's project; who may have it is decided by ghinstall.
func TestGitTokens_AreAskedForByTheRunnersOwnerInTheProject(t *testing.T) {
	rn := &model.Runner{ID: bson.NewObjectID(), TenantID: "team", OwnerID: "bob"}
	r := &model.Run{ID: bson.NewObjectID(), TenantID: "team", OwnerID: "bob", TaskKey: "DEMO-1", RunnerID: &rn.ID, State: model.RunRunning, Repos: []string{"acme/app"}}
	task, app := &taskmodel.Task{ProjectID: bson.NewObjectID()}, newUsedBy(t)
	s := &Runs{cfg: RunConfig{Runs: oneRunOfTask(t, r), Tasks: givenTasks(t, task), Log: zap.NewNop()}, app: app.app}
	ctx, id := as("bob"), r.ID.Hex()
	want := &ghinstall.Use{TenantID: "team", PersonID: "bob", ProjectID: task.ProjectID}
	for name, ask := range map[string]func() error{
		"push": func() error { _, _, err := s.PushToken(ctx, rn, id, "acme/app"); return err },
		"pull": func() error { _, _, err := s.PullToken(ctx, rn, id, "acme/app"); return err },
		"pr":   func() error { _, err := s.OpenPR(ctx, rn, id, "acme/app", "hero/DEMO-1", "main"); return err },
		"cached": func() error {
			_, err := s.GitOperationToken(ctx, rn, &GitOperation{Kind: GitPush, RunID: id, Repo: "acme/app"})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			app.uses = nil
			require.ErrorContains(t, ask(), "stop here")
			require.Equal(t, []*ghinstall.Use{want}, app.uses)
		})
	}
	app.uses = nil
	ok, _ := s.AppAccess(ctx, rn, "acme/app")
	require.False(t, ok)
	require.Equal(t, []*ghinstall.Use{{TenantID: "team", PersonID: "bob"}}, app.uses)
}
