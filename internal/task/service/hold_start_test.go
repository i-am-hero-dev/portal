package service

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/audit"
	"iamhero.dev/internal/event"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// heldWorld is the tasks of several tenants behind the mocks of their storage,
// with the real services that settle what waits.
type heldWorld struct {
	svc     *TaskService
	rows    map[bson.ObjectID]*model.Task
	commits *mocks.CommitStates
	// projects answer nothing unless a test says so: settling a hold reads and
	// writes no workflow.
	projects *projectmocks.Storage
}

func newHeldWorld(t *testing.T, rows ...*model.Task) *heldWorld {
	t.Helper()
	w := &heldWorld{rows: map[bson.ObjectID]*model.Task{}, commits: mocks.NewCommitStates(t), projects: projectmocks.NewStorage(t)}
	for _, row := range rows {
		w.rows[row.ID] = row
	}
	mine := func(ctx context.Context, ids ...bson.ObjectID) (out []*model.Task) {
		for _, id := range ids {
			if row := w.rows[id]; row != nil && row.TenantID == tenant.Get(ctx) {
				c := *row
				out = append(out, &c)
			}
		}
		return out
	}
	store, held, waits := mocks.NewStorage(t), mocks.NewHoldReader(t), mocks.NewWaitReader(t)
	held.EXPECT().FindMayBeHeldAnywhere(mock.Anything).Return(slices.Collect(maps.Values(w.rows)), nil).Maybe()
	store.EXPECT().FindByID(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) (*model.Task, error) {
		found := mine(ctx, id)
		require.Len(t, found, 1, "each task is settled in its own tenant")
		return found[0], nil
	})
	store.EXPECT().Update(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, row *model.Task) error {
		require.Equal(t, row.TenantID, tenant.Get(ctx), "each task is stored in its own tenant")
		c := *row
		w.rows[row.ID] = &c
		return nil
	}).Maybe()
	waits.EXPECT().FindWaitFields(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, a, b []bson.ObjectID) ([]*model.Task, error) {
		return mine(ctx, slices.Concat(a, b)...), nil
	}).Maybe()
	waits.EXPECT().FindTaskStates(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, keys []string, ids []bson.ObjectID) ([]*model.Task, error) {
		require.Empty(t, keys)
		return mine(ctx, ids...), nil
	}).Maybe()
	verdicts := mocks.NewReviewVerdicts(t)
	// own matches ids of tasks of the tenant the call is made for.
	own := func(ctx context.Context, ids []bson.ObjectID) bool { return len(mine(ctx, ids...)) == len(ids) }
	verdicts.EXPECT().FindReviewVerdicts(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, ids []bson.ObjectID) ([]*model.Comment, error) {
		require.True(t, own(ctx, ids))
		return nil, nil
	}).Maybe()

	all := struct {
		*mocks.Storage
		*mocks.HoldReader
		*mocks.WaitReader
	}{store, held, waits}
	svc, err := New(Config{Storage: all, ProjectStorage: w.projects, Publisher: event.NewNoopPublisher(zap.NewNop()), AuditService: audit.NewNoOpService(), Logger: zap.NewNop()})
	require.NoError(t, err)
	comments, err := NewCommentService(CommentConfig{Storage: struct {
		*mocks.CommentStorage
		*mocks.ReviewVerdicts
	}{mocks.NewCommentStorage(t), verdicts}, TaskStorage: all, Publisher: event.NewNoopPublisher(zap.NewNop()), Logger: zap.NewNop()})
	require.NoError(t, err)
	w.commits.EXPECT().OpenPulls(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID][]task.OpenPull, error) {
		require.True(t, own(ctx, ids))
		return nil, nil
	}).Maybe()
	comments.SetCommitStates(w.commits)
	svc.SetHolds(comments)
	w.svc = svc
	return w
}

// states is the status of every task and the one it goes back to.
func (w *heldWorld) states(t *testing.T) map[string][2]string {
	t.Helper()
	got := map[string][2]string{}
	for _, row := range w.rows {
		got[row.Key] = [2]string{row.Status, row.HeldFrom}
		assert.LessOrEqual(t, len(row.HeldLog), 2, row.Key)
	}
	return got
}

func heldRow(who, key, status string) *model.Task {
	return &model.Task{ID: bson.NewObjectID(), TenantID: who, ProjectID: bson.NewObjectID(), Key: key, Status: status}
}

// The start of the hub moves what waited before hold was a stored status, in
// every tenant, and nothing else. A second run changes nothing.
func TestSettleHolds_MovesWhatWaitsAndNothingElse(t *testing.T) {
	const sha = "a1b2c3d400000000000000000000000000000000"
	open := heldRow("acme", "DEMO-1", "in_progress")
	depends := func(key, status string) *model.Task {
		row := heldRow("acme", key, status)
		row.DependsOn = []bson.ObjectID{open.ID}
		return row
	}
	asked := heldRow("acme", "DEMO-3", "in_progress")
	asked.Questions = []model.Question{{ID: "Q1", Text: "Which one?"}}
	deployed := func(key string) *model.Task {
		row := heldRow("acme", key, "review")
		row.HeldBy = &model.HeldReason{Kind: model.HeldDeploy, Ref: sha}
		return row
	}
	shipped, waits := deployed("DEMO-7"), deployed("DEMO-8")
	other := heldRow("other", "SHOP-1", "custom")
	other.HeldBy = &model.HeldReason{Kind: model.HeldOther, Text: "a part"}
	w := newHeldWorld(t, open, depends("DEMO-2", "todo"), asked, depends("DEMO-4", "done"), depends("DEMO-5", "someday"),
		heldRow("acme", "DEMO-6", "review"), shipped, waits, other)
	w.commits.EXPECT().CommitsLive(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, asked map[bson.ObjectID][]string) (map[bson.ObjectID]map[string]bool, error) {
		require.Equal(t, "acme", tenant.Get(ctx))
		for id, shas := range asked {
			require.Contains(t, []bson.ObjectID{shipped.ID, waits.ID}, id)
			require.Equal(t, []string{sha}, shas)
		}
		return map[bson.ObjectID]map[string]bool{shipped.ID: {sha: true}, waits.ID: {sha: false}}, nil
	})

	want := map[string][2]string{
		"DEMO-1": {"in_progress", ""}, "DEMO-2": {"hold", "todo"}, "DEMO-3": {"hold", "in_progress"}, "DEMO-4": {"done", ""},
		"DEMO-5": {"someday", ""}, "DEMO-6": {"review", ""}, "DEMO-7": {"review", ""}, "DEMO-8": {"hold", "review"}, "SHOP-1": {"hold", "custom"},
	}
	for range 2 {
		require.NoError(t, w.svc.SettleHolds(context.Background()))
		assert.Equal(t, want, w.states(t))
	}
}

// A workflow of a project may have a status hold of its own, saved by an older
// hub. A task in it has nowhere to go back to and stays as it is; a task that
// waits goes to hold and back.
func TestSettleHolds_OwnStatusHoldIsNotTouched(t *testing.T) {
	open := heldRow("acme", "DEMO-1", "queued")
	row := func(key, status string, waits bool) *model.Task {
		r := heldRow("acme", key, status)
		if waits {
			r.DependsOn = []bson.ObjectID{open.ID}
		}
		return r
	}
	w := newHeldWorld(t, open, row("DEMO-2", "hold", false), row("DEMO-3", "hold", true), row("DEMO-4", "queued", true))
	own := [2]string{"hold", ""}
	want := map[string][2]string{"DEMO-1": {"queued", ""}, "DEMO-2": own, "DEMO-3": own, "DEMO-4": {"hold", "queued"}}
	for range 2 {
		require.NoError(t, w.svc.SettleHolds(context.Background()))
		assert.Equal(t, want, w.states(t))
	}

	w.rows[open.ID].Status = model.StatusDone
	require.NoError(t, w.svc.SettleHolds(context.Background()))
	want["DEMO-1"], want["DEMO-4"] = [2]string{"done", ""}, [2]string{"queued", ""}
	assert.Equal(t, want, w.states(t))
}

// The way out of a status hold of one's own that the update of the hub names:
// cancel the task, then give it another status of the workflow.
func TestUpdate_LeavesAnOwnStatusHold(t *testing.T) {
	stuck := heldRow("acme", "DEMO-1", "hold")
	w := newHeldWorld(t, stuck)
	w.projects.EXPECT().FindByID(mock.Anything, stuck.ProjectID).Return(&projectmodel.Project{ID: stuck.ProjectID, Settings: projectmodel.Settings{StatusWorkflow: &model.StatusWorkflow{
		Statuses:    []string{"queued", "hold", "done"},
		Transitions: map[string][]string{"queued": {"hold"}, "hold": {"done"}},
	}}}, nil)
	why, ctx := "renaming the status", tenant.Set(context.Background(), "acme")
	for _, status := range []string{model.StatusCancelled, "queued"} {
		_, err := w.svc.Update(ctx, stuck.ID.Hex(), &task.UpdateInput{Status: &status, Reason: &why})
		require.NoError(t, err)
	}
	assert.Equal(t, map[string][2]string{"DEMO-1": {"queued", ""}}, w.states(t))
}
