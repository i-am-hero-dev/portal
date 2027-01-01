package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/internal/runner/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

func TestSessionGoals_VersionsFollowTheTask(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	task := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "DEMO-1", Title: "one", Status: "in_progress"}
	store, tasks, rules := svcmocks.NewGoalStore(t), svcmocks.NewGoalTasks(t), svcmocks.NewGoalRules(t)
	var run, row = (*model.Run)(nil), (*model.RunDefault)(nil)
	store.EXPECT().GoalRun(mock.Anything, "alice", task.ID).RunAndReturn(func(context.Context, string, bson.ObjectID) (*model.Run, error) {
		if run == nil {
			return nil, nil
		}
		return deepCopy(t, run), nil
	})
	store.EXPECT().SetGoal(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, on *model.Run, prev int64, g *model.SessionGoal) (bool, error) {
		require.Equal(t, run.ID, on.ID)
		if have := run.Goal; have == nil && prev != 0 || have != nil && have.Version != prev {
			return false, nil
		}
		run.Goal = g
		return true, nil
	})
	// meanwhile is called once, after a refresh has read the task.
	var meanwhile func()
	tasks.EXPECT().FindByID(mock.Anything, task.ID).RunAndReturn(func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
		read := *task
		if f := meanwhile; f != nil {
			meanwhile = nil
			f()
		}
		return &read, nil
	})
	rules.EXPECT().ForProject(mock.Anything, task.ProjectID).RunAndReturn(func(ctx context.Context, _ bson.ObjectID) (*model.RunDefault, error) {
		require.Equal(t, "alice", tenant.Get(ctx))
		if row == nil {
			return nil, storage.ErrNoRunDefault
		}
		return row, nil
	})
	goals := service.SessionGoals{Store: store, Tasks: tasks, Rules: rules}
	require.NoError(t, goals.Refresh(ctx, task.ID), "no session: nothing to do")

	run = &model.Run{ID: bson.NewObjectID(), TenantID: "alice", TaskID: task.ID, Mode: model.ModeAuto, Pipeline: model.SessionPipeline, State: model.RunRunning, LeaseEpoch: 4, KeeperSession: true}
	require.NoError(t, goals.Refresh(ctx, task.ID))
	require.EqualValues(t, 1, run.Goal.Version, "a session from before goals gets its first one")
	require.EqualValues(t, 4, run.Goal.Epoch)
	require.NoError(t, goals.Refresh(ctx, task.ID))
	require.EqualValues(t, 1, run.Goal.Version, "the same text is the same version")

	// The durable check has no tenant in its context and sees new rules.
	row = &model.RunDefault{GoalRules: "Write in English."}
	require.NoError(t, goals.RefreshRun(context.Background(), run))
	require.EqualValues(t, 2, run.Goal.Version)
	require.Contains(t, run.Goal.Text, "Write in English.")

	// Edits that race: a refresh that read the task before the last edit, and is
	// overtaken by the refresh of that edit, reads again. The last text wins.
	task.Title = "title older"
	meanwhile = func() {
		task.Title = "title newest"
		require.NoError(t, goals.Refresh(ctx, task.ID))
	}
	require.NoError(t, goals.Refresh(ctx, task.ID))
	require.Contains(t, run.Goal.Text, "title newest")
	require.EqualValues(t, 3, run.Goal.Version)

	task.Title, task.Status = "closed text", taskmodel.StatusDone
	require.NoError(t, goals.Refresh(ctx, task.ID))
	require.EqualValues(t, 3, run.Goal.Version, "a closed task gives no new goal")

	// A stopping session is not asked about at all.
	task.Title, task.Status = "stopped text", "in_progress"
	stopping := deepCopy(t, run)
	stopping.TaskStop = true
	require.NoError(t, goals.RefreshRun(context.Background(), stopping))
	require.EqualValues(t, 3, run.Goal.Version, "a stopping session gets no new goal")
}
