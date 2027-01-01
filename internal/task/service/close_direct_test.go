package service

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

const goodWhy = "shipped by hand outside the flow, checked on prod"

// closeFixture keeps tasks in a map and, unlike depFixture, saves what Update
// writes, so the steps of a direct close see each other's result.
type closeFixture struct {
	tasks   map[bson.ObjectID]*taskmodel.Task
	project bson.ObjectID
	saves   int
}

func newCloseFixture() *closeFixture {
	return &closeFixture{tasks: map[bson.ObjectID]*taskmodel.Task{}, project: bson.NewObjectID()}
}

func (f *closeFixture) add(key, status string, parent *bson.ObjectID, dependsOn ...bson.ObjectID) *taskmodel.Task {
	t := &taskmodel.Task{
		ID: bson.NewObjectID(), ProjectID: f.project, Key: key, Title: key, ParentTaskID: parent,
		Status: status, Type: "chore", Priority: "medium", DependsOn: dependsOn,
	}
	f.tasks[t.ID] = t
	return t
}

func (f *closeFixture) service(t *testing.T) (*TaskService, *mockPublisher) {
	t.Helper()
	ts := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
			got, ok := f.tasks[id]
			if !ok {
				return nil, task.ErrTaskNotFound
			}
			cp := *got
			return &cp, nil
		},
		findByParentIDFn: func(_ context.Context, parent bson.ObjectID) ([]*taskmodel.Task, error) {
			var out []*taskmodel.Task
			for _, tk := range f.tasks {
				if tk.ParentTaskID != nil && *tk.ParentTaskID == parent {
					out = append(out, tk)
				}
			}
			return out, nil
		},
		updateFn: func(_ context.Context, tk *taskmodel.Task) error {
			cp := *tk
			f.tasks[tk.ID] = &cp
			f.saves++
			return nil
		},
	}
	ps := &mockProjectStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*projectmodel.Project, error) {
			return projectWithWorkflow(id), nil
		},
	}
	return newTestService(t, ts, ps)
}

func closeIn(why string) *task.UpdateInput {
	done := taskmodel.StatusDone
	return &task.UpdateInput{Status: &done, Reason: &why, CloseDirect: true}
}

func TestTaskService_CloseDirect_FromTodoRecordsAutoTransitions(t *testing.T) {
	f := newCloseFixture()
	tk := f.add("HERO-1", "todo", nil)
	svc, pub := f.service(t)

	got, err := svc.Update(testCtx(), tk.ID.Hex(), closeIn(goodWhy))
	require.NoError(t, err)
	assert.Equal(t, "done", got.Status)
	assert.NotNil(t, got.CompletedAt)

	require.Len(t, got.StatusHistory, 3)
	want := [][2]string{{"todo", "in_progress"}, {"in_progress", "review"}, {"review", "done"}}
	for i, ch := range got.StatusHistory {
		assert.Equal(t, want[i][0], ch.From)
		assert.Equal(t, want[i][1], ch.To)
		assert.True(t, ch.Auto, "step %d is marked auto", i)
		assert.Equal(t, goodWhy, ch.Reason)
		assert.Equal(t, "user", ch.ActorType)
	}

	// Listeners see the normal trail: one task.updated per step, and
	// task.completed once, for the last step.
	counts := map[string]int{}
	for _, e := range pub.published {
		counts[e.EventType]++
	}
	assert.Equal(t, 3, counts["task.updated"])
	assert.Equal(t, 1, counts["task.completed"])
}

func TestTaskService_CloseDirect_FromReviewIsOneStep(t *testing.T) {
	f := newCloseFixture()
	tk := f.add("HERO-1", "review", nil)
	svc, _ := f.service(t)

	got, err := svc.Update(testCtx(), tk.ID.Hex(), closeIn(goodWhy))
	require.NoError(t, err)
	require.Len(t, got.StatusHistory, 1)
	assert.Equal(t, "review", got.StatusHistory[0].From)
	assert.True(t, got.StatusHistory[0].Auto)
}

func TestTaskService_CloseDirect_FromCancelledReactivatesFirst(t *testing.T) {
	f := newCloseFixture()
	tk := f.add("HERO-1", "cancelled", nil)
	tk.CancelReason = "dropped"
	svc, _ := f.service(t)

	got, err := svc.Update(testCtx(), tk.ID.Hex(), closeIn(goodWhy))
	require.NoError(t, err)
	assert.Equal(t, "done", got.Status)
	assert.Empty(t, got.CancelReason)
	assert.Len(t, got.StatusHistory, 3) // cancelled → in_progress → review → done
}

func TestTaskService_CloseDirect_ExplanationIsValidated(t *testing.T) {
	bad := []string{"", "   ", "done", "ok", "fixed", "done done done", "ok. ok. ok. ok.", "123456789", "…………………………"}
	for _, why := range bad {
		f := newCloseFixture()
		tk := f.add("HERO-1", "todo", nil)
		svc, _ := f.service(t)
		_, err := svc.Update(testCtx(), tk.ID.Hex(), closeIn(why))
		requireValidation(t, err)
		assert.Equal(t, "todo", f.tasks[tk.ID].Status, "%q must leave the task untouched", why)
		assert.Zero(t, f.saves)
	}

	f := newCloseFixture()
	tk := f.add("HERO-1", "todo", nil)
	svc, _ := f.service(t)
	in := closeIn("")
	in.Reason = nil
	_, err := svc.Update(testCtx(), tk.ID.Hex(), in)
	requireValidation(t, err)
}

func TestTaskService_CloseDirect_RefusesOpenDependenciesAndTouchesNothing(t *testing.T) {
	f := newCloseFixture()
	dep := f.add("HERO-1", "in_progress", nil)
	tk := f.add("HERO-2", "todo", nil, dep.ID)
	svc, _ := f.service(t)

	_, err := svc.Update(testCtx(), tk.ID.Hex(), closeIn(goodWhy))
	requireValidation(t, err)
	assert.Contains(t, err.Error(), "HERO-1")
	assert.Equal(t, "todo", f.tasks[tk.ID].Status, "not half-moved to in_progress")
	assert.Zero(t, f.saves)

	// Once the dependency is done the same close goes through.
	f.tasks[dep.ID].Status = "done"
	_, err = svc.Update(testCtx(), tk.ID.Hex(), closeIn(goodWhy))
	require.NoError(t, err)
}

func TestTaskService_CloseDirect_OpenSubtasksNeedConfirm(t *testing.T) {
	f := newCloseFixture()
	parent := f.add("HERO-1", "todo", nil)
	f.add("HERO-2", "todo", &parent.ID)
	svc, _ := f.service(t)

	_, err := svc.Update(testCtx(), parent.ID.Hex(), closeIn(goodWhy))
	var open *task.OpenSubtasksError
	require.ErrorAs(t, err, &open)
	assert.Zero(t, f.saves)

	in := closeIn(goodWhy)
	in.CloseWithOpenSubtasks = true
	_, err = svc.Update(testCtx(), parent.ID.Hex(), in)
	require.NoError(t, err)
	assert.Equal(t, "done", f.tasks[parent.ID].Status)
}

func TestTaskService_CloseDirect_AgentIsRefused(t *testing.T) {
	f := newCloseFixture()
	tk := f.add("HERO-1", "todo", nil)
	svc, _ := f.service(t)
	ctx := actor.Set(testCtx(), actor.Actor{ID: "tok1", Type: actor.TypeAgent, Name: "planner"})

	_, err := svc.Update(ctx, tk.ID.Hex(), closeIn(goodWhy))
	var de *errx.Error
	require.ErrorAs(t, err, &de)
	assert.Equal(t, errx.KindForbidden, de.Kind())
	assert.Zero(t, f.saves)
}

// The MCP update_task and the REST API build their UpdateInput from
// Status/Reason only (no CloseDirect, no Checkoff): todo → done stays refused
// by the workflow, with or without an explanation.
func TestTaskService_NormalUpdate_TodoToDoneStillRefused(t *testing.T) {
	f := newCloseFixture()
	tk := f.add("HERO-1", "todo", nil)
	svc, _ := f.service(t)
	done := taskmodel.StatusDone
	why := goodWhy

	_, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Status: &done, Reason: &why})
	require.ErrorIs(t, err, task.ErrInvalidTransition)
	assert.Equal(t, "todo", f.tasks[tk.ID].Status)
	assert.Zero(t, f.saves)
}

// A cancelled or someday task comes back to any open status, but not straight
// to done: that would skip the review. The refusal says the way.
func TestTaskService_NormalUpdate_CancelledOrSomedayToDoneIsRefused(t *testing.T) {
	agent := actor.Set(testCtx(), actor.Actor{ID: "tok1", Type: actor.TypeAgent, Name: "planner"})
	done, why := taskmodel.StatusDone, goodWhy
	for from, says := range map[string]string{
		taskmodel.StatusCancelled: "cannot move cancelled → done; allowed from cancelled: todo, in_progress, review; to reach done go through in_progress → review",
		taskmodel.StatusSomeday:   "cannot move someday → done; allowed from someday: todo, in_progress, review, cancelled; to reach done go through in_progress → review",
	} {
		for who, ctx := range map[string]context.Context{"agent": agent, "person over REST": testCtx()} {
			t.Run(from+", "+who, func(t *testing.T) {
				f := newCloseFixture()
				tk := f.add("HERO-1", from, nil)
				svc, _ := f.service(t)
				_, err := svc.Update(ctx, tk.ID.Hex(), &task.UpdateInput{Status: &done, Reason: &why})
				require.ErrorIs(t, err, task.ErrInvalidTransition)
				assert.Equal(t, http.StatusUnprocessableEntity, errx.HTTPStatus(err))
				require.ErrorContains(t, err, says)
				assert.Equal(t, from, f.tasks[tk.ID].Status)
				assert.Zero(t, f.saves)

				for _, open := range []string{taskmodel.StatusTodo, taskmodel.StatusInProgress, taskmodel.StatusReview} {
					again := f.add("HERO-2", from, nil)
					got, err := svc.Update(ctx, again.ID.Hex(), &task.UpdateInput{Status: &open})
					require.NoError(t, err, open)
					assert.Equal(t, open, got.Status)
				}
			})
		}
	}
}
