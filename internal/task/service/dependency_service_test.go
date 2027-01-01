package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// depFixture is an in-memory task graph for dependency tests. Lookups of
// unknown IDs return NotFound, like the tenant-scoped storage does.
type depFixture struct {
	tasks   map[bson.ObjectID]*taskmodel.Task
	project bson.ObjectID
	saved   *taskmodel.Task
}

func newDepFixture() *depFixture {
	return &depFixture{tasks: map[bson.ObjectID]*taskmodel.Task{}, project: bson.NewObjectID()}
}

func (f *depFixture) add(key, status string, dependsOn ...bson.ObjectID) *taskmodel.Task {
	t := &taskmodel.Task{
		ID: bson.NewObjectID(), ProjectID: f.project, Key: key, Title: key,
		Status: status, Type: "chore", Priority: "medium", DependsOn: dependsOn,
	}
	f.tasks[t.ID] = t
	return t
}

func (f *depFixture) service(t *testing.T) *TaskService {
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
		updateFn: func(_ context.Context, t *taskmodel.Task) error { f.saved = t; return nil },
	}
	ps := &mockProjectStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*projectmodel.Project, error) {
			return projectWithWorkflow(id), nil
		},
	}
	svc, _ := newTestService(t, ts, ps)
	return svc
}

func requireValidation(t *testing.T, err error) {
	t.Helper()
	var de *errx.Error
	require.ErrorAs(t, err, &de)
	assert.Equal(t, errx.KindValidation, de.Kind())
}

func TestTaskService_Update_DependsOn_SetsAndClears(t *testing.T) {
	f := newDepFixture()
	dep := f.add("HERO-1", "todo")
	tk := f.add("HERO-2", "todo")
	svc := f.service(t)

	got, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{DependsOn: []string{dep.ID.Hex(), dep.ID.Hex()}})
	require.NoError(t, err)
	assert.Equal(t, []bson.ObjectID{dep.ID}, got.DependsOn, "duplicates collapse")

	f.tasks[tk.ID] = got
	got, err = svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{DependsOn: []string{}})
	require.NoError(t, err)
	assert.Nil(t, got.DependsOn)
}

func TestTaskService_Update_DependsOn_RejectsSelfCycleAndMissing(t *testing.T) {
	f := newDepFixture()
	a := f.add("HERO-1", "todo")
	b := f.add("HERO-2", "todo", a.ID) // b depends on a
	svc := f.service(t)

	_, err := svc.Update(testCtx(), a.ID.Hex(), &task.UpdateInput{DependsOn: []string{a.ID.Hex()}})
	require.ErrorIs(t, err, task.ErrCircularDependency)

	_, err = svc.Update(testCtx(), a.ID.Hex(), &task.UpdateInput{DependsOn: []string{b.ID.Hex()}})
	require.ErrorIs(t, err, task.ErrCircularDependency, "a -> b -> a")

	_, err = svc.Update(testCtx(), a.ID.Hex(), &task.UpdateInput{DependsOn: []string{bson.NewObjectID().Hex()}})
	requireValidation(t, err)

	_, err = svc.Update(testCtx(), a.ID.Hex(), &task.UpdateInput{DependsOn: []string{"not-an-id"}})
	requireValidation(t, err)
}

func TestTaskService_Update_Done_BlockedByOpenDependency(t *testing.T) {
	f := newDepFixture()
	dep := f.add("HERO-1", "in_progress")
	tk := f.add("HERO-2", "review", dep.ID)
	svc := f.service(t)

	done := "done"
	_, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Status: &done})
	requireValidation(t, err)
	assert.Contains(t, err.Error(), "HERO-1")
	assert.Nil(t, f.saved, "nothing persisted")

	dep.Status = "done"
	got, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Status: &done})
	require.NoError(t, err)
	assert.Equal(t, "done", got.Status)
}

func TestTaskService_Update_Done_DeletedDependencyDoesNotBlock(t *testing.T) {
	f := newDepFixture()
	tk := f.add("HERO-2", "review", bson.NewObjectID()) // dependency no longer exists
	svc := f.service(t)

	done := "done"
	_, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Status: &done})
	require.NoError(t, err)
}

// A dependency that was deleted, by itself or with its project, does not lock
// the list: the others can be added and removed, and so can it.
func TestTaskService_Update_DependsOn_DeletedOneDoesNotLockTheList(t *testing.T) {
	f := newDepFixture()
	gone := bson.NewObjectID()
	a, b := f.add("HERO-1", "todo"), f.add("HERO-2", "todo")
	tk := f.add("HERO-3", "todo", gone, a.ID)
	svc := f.service(t)
	for _, want := range [][]bson.ObjectID{{gone, a.ID, b.ID}, {gone, b.ID}, {b.ID}} {
		ids := make([]string, 0, len(want))
		for _, id := range want {
			ids = append(ids, id.Hex())
		}
		got, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{DependsOn: ids})
		require.NoError(t, err)
		assert.Equal(t, want, got.DependsOn)
		f.tasks[tk.ID] = got
	}
	_, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{DependsOn: []string{b.ID.Hex(), gone.Hex()}})
	requireValidation(t, err) // it is not in the list any more
}
