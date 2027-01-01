package service

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// treeStore is an in-memory task tree for the move tests: tasks by ID,
// children found by scanning, Update writes back.
type treeStore struct {
	*mockStorage
	tasks map[bson.ObjectID]*taskmodel.Task
}

func newTreeStore() *treeStore {
	ts := &treeStore{tasks: map[bson.ObjectID]*taskmodel.Task{}}
	ts.mockStorage = &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
			if t, ok := ts.tasks[id]; ok {
				c := *t
				return &c, nil
			}
			return nil, task.ErrTaskNotFound
		},
		findByParentIDFn: func(_ context.Context, pid bson.ObjectID) ([]*taskmodel.Task, error) {
			var out []*taskmodel.Task
			for _, t := range ts.tasks {
				if t.ParentTaskID != nil && *t.ParentTaskID == pid {
					c := *t
					out = append(out, &c)
				}
			}
			return out, nil
		},
		updateFn: func(_ context.Context, t *taskmodel.Task) error {
			c := *t
			ts.tasks[t.ID] = &c
			return nil
		},
		countByParentStatusFn: func(_ context.Context, _ bson.ObjectID, _ string) (int64, error) { return 1, nil },
	}
	return ts
}

// add stores a task; parent may be nil.
func (ts *treeStore) add(project bson.ObjectID, parent *taskmodel.Task, status string) *taskmodel.Task {
	t := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: project, Status: status, Key: "T-" + bson.NewObjectID().Hex()[20:]}
	if parent != nil {
		t.ParentTaskID = &parent.ID
	}
	ts.tasks[t.ID] = t
	return t
}

// projectStoreFor answers the workflow lookup of the auto-complete/revert
// follow-ups with the default workflow.
func projectStoreFor(id bson.ObjectID) *mockProjectStorage {
	return &mockProjectStorage{findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
		return &projectmodel.Project{ID: id, Key: "T"}, nil
	}}
}

func moveTo(parent *taskmodel.Task) *task.UpdateInput {
	s := ""
	if parent != nil {
		s = parent.ID.Hex()
	}
	return &task.UpdateInput{ParentTaskID: &s}
}

func TestTaskService_Update_Parent_MovesAndDetaches(t *testing.T) {
	proj := bson.NewObjectID()
	ts := newTreeStore()
	oldEpic := ts.add(proj, nil, taskmodel.StatusInProgress)
	newEpic := ts.add(proj, nil, taskmodel.StatusInProgress)
	ts.add(proj, newEpic, taskmodel.StatusTodo) // one existing child
	child := ts.add(proj, oldEpic, taskmodel.StatusTodo)
	svc, _ := newTestService(t, ts.mockStorage, &mockProjectStorage{})

	moved, err := svc.Update(testCtx(), child.ID.Hex(), moveTo(newEpic))
	require.NoError(t, err)
	require.NotNil(t, moved.ParentTaskID)
	assert.Equal(t, newEpic.ID, *moved.ParentTaskID)
	assert.Equal(t, 1, moved.DependencyOrder, "goes last among the new siblings")

	detached, err := svc.Update(testCtx(), child.ID.Hex(), moveTo(nil))
	require.NoError(t, err)
	assert.Nil(t, detached.ParentTaskID)
}

func TestTaskService_Update_Parent_Guards(t *testing.T) {
	proj, other := bson.NewObjectID(), bson.NewObjectID()
	ts := newTreeStore()
	root := ts.add(proj, nil, taskmodel.StatusTodo)
	mid := ts.add(proj, root, taskmodel.StatusTodo)
	leaf := ts.add(proj, mid, taskmodel.StatusTodo)
	foreign := ts.add(other, nil, taskmodel.StatusTodo)
	// A 4-level chain a>b>c>d: moving root (3 levels: root>mid>leaf) under d would be level 7.
	a := ts.add(proj, nil, taskmodel.StatusTodo)
	b := ts.add(proj, a, taskmodel.StatusTodo)
	c := ts.add(proj, b, taskmodel.StatusTodo)
	d := ts.add(proj, c, taskmodel.StatusTodo)
	loose := ts.add(proj, nil, taskmodel.StatusTodo)
	svc, _ := newTestService(t, ts.mockStorage, &mockProjectStorage{})

	cases := []struct {
		name   string
		id     *taskmodel.Task
		parent *taskmodel.Task
		want   string
	}{
		{"self", mid, mid, "its own parent"},
		{"own child", root, mid, "own subtask"},
		{"own grandchild", root, leaf, "own subtask"},
		{"other project", mid, foreign, "own project"},
		{"branch too deep", root, d, ""},
	}
	for _, tc := range cases {
		_, err := svc.Update(testCtx(), tc.id.ID.Hex(), moveTo(tc.parent))
		require.Error(t, err, tc.name)
		if tc.want != "" {
			assert.Contains(t, err.Error(), tc.want, tc.name)
		} else {
			assert.ErrorIs(t, err, task.ErrSubtaskNesting, tc.name)
		}
	}
	// A single task still fits under the deepest level's parent (level 3 -> 4).
	_, err := svc.Update(testCtx(), loose.ID.Hex(), moveTo(c))
	assert.NoError(t, err)
	// Nothing changed by the refused moves.
	assert.Nil(t, ts.tasks[root.ID].ParentTaskID)
	assert.Equal(t, root.ID, *ts.tasks[mid.ID].ParentTaskID)
}

func TestTaskService_Update_Parent_UnknownAndUnchanged(t *testing.T) {
	proj := bson.NewObjectID()
	ts := newTreeStore()
	epic := ts.add(proj, nil, taskmodel.StatusTodo)
	child := ts.add(proj, epic, taskmodel.StatusTodo)
	svc, _ := newTestService(t, ts.mockStorage, &mockProjectStorage{})

	bad := "not-an-id"
	_, err := svc.Update(testCtx(), child.ID.Hex(), &task.UpdateInput{ParentTaskID: &bad})
	assert.ErrorIs(t, err, task.ErrParentNotFound)

	updates := 0
	ts.updateFn = func(_ context.Context, _ *taskmodel.Task) error { updates++; return nil }
	_, err = svc.Update(testCtx(), child.ID.Hex(), moveTo(epic))
	require.NoError(t, err)
	assert.Equal(t, 1, updates, "same parent: only the task itself is stored, no sibling or parent writes")
}

func TestTaskService_Update_Parent_DropsBlockerFromOldSiblings(t *testing.T) {
	proj := bson.NewObjectID()
	ts := newTreeStore()
	oldEpic := ts.add(proj, nil, taskmodel.StatusInProgress)
	newEpic := ts.add(proj, nil, taskmodel.StatusInProgress)
	blocker := ts.add(proj, oldEpic, taskmodel.StatusTodo)
	waiting := ts.add(proj, oldEpic, taskmodel.StatusTodo)
	waiting.BlockedBy = []bson.ObjectID{blocker.ID}
	blocker.BlockedBy = []bson.ObjectID{waiting.ID}
	svc, _ := newTestService(t, ts.mockStorage, &mockProjectStorage{})

	_, err := svc.Update(testCtx(), blocker.ID.Hex(), moveTo(newEpic))
	require.NoError(t, err)
	assert.Empty(t, ts.tasks[waiting.ID].BlockedBy, "the moved task no longer blocks its former sibling")
	assert.Empty(t, ts.tasks[blocker.ID].BlockedBy, "the moved task's own blockers belonged to the old siblings")
}

func TestTaskService_Update_Parent_OpenTaskReopensDoneParent(t *testing.T) {
	proj := bson.NewObjectID()
	ts := newTreeStore()
	doneEpic := ts.add(proj, nil, taskmodel.StatusDone)
	open := ts.add(proj, nil, taskmodel.StatusTodo)
	svc, _ := newTestService(t, ts.mockStorage, projectStoreFor(proj))

	_, err := svc.Update(testCtx(), open.ID.Hex(), moveTo(doneEpic))
	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusInProgress, ts.tasks[doneEpic.ID].Status, "an open subtask reopens a finished parent")
}

func TestTaskService_Update_Parent_LeavingLastOpenTaskCompletesOldParent(t *testing.T) {
	proj := bson.NewObjectID()
	ts := newTreeStore()
	oldEpic := ts.add(proj, nil, taskmodel.StatusInProgress)
	ts.add(proj, oldEpic, taskmodel.StatusDone)
	open := ts.add(proj, oldEpic, taskmodel.StatusTodo)
	svc, _ := newTestService(t, ts.mockStorage, projectStoreFor(proj))
	// After the move no open child is left under the old parent.
	ts.countByParentStatusFn = func(_ context.Context, pid bson.ObjectID, _ string) (int64, error) {
		var n int64
		for _, c := range ts.tasks {
			if c.ParentTaskID != nil && *c.ParentTaskID == pid && c.Status != taskmodel.StatusDone {
				n++
			}
		}
		return n, nil
	}

	_, err := svc.Update(testCtx(), open.ID.Hex(), moveTo(nil))
	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusDone, ts.tasks[oldEpic.ID].Status)
}

// The event of the moved task names its new parent only, and the old one may be finished now.
func TestTaskService_Update_Parent_TellsTheOldParent(t *testing.T) {
	for _, status := range []string{taskmodel.StatusTodo, taskmodel.StatusDone} {
		proj := bson.NewObjectID()
		ts := newTreeStore()
		old := ts.add(proj, nil, taskmodel.StatusReview)
		moved := ts.add(proj, old, status)
		svc, pub := newTestService(t, ts.mockStorage, projectStoreFor(proj))
		_, err := svc.Update(testCtx(), moved.ID.Hex(), moveTo(nil))
		require.NoError(t, err)
		told := 0
		for _, e := range pub.published {
			if e.EventType == "task.updated" && strings.Contains(string(e.Data), `"id":"`+old.ID.Hex()+`"`) {
				told++
			}
		}
		assert.Positive(t, told, "a moved subtask that is "+status)
	}
}
