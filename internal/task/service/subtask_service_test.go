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
)

func TestTaskService_Create_Subtask_Valid(t *testing.T) {
	parentOID := bson.NewObjectID()
	projectOID := bson.NewObjectID()

	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
			if id == parentOID {
				return &taskmodel.Task{ID: parentOID, ProjectID: projectOID}, nil
			}
			return nil, task.ErrTaskNotFound
		},
		findByParentIDFn: func(_ context.Context, _ bson.ObjectID) ([]*taskmodel.Task, error) {
			return []*taskmodel.Task{{ID: bson.NewObjectID()}}, nil // 1 existing sibling
		},
		nextNumberFn: func(_ context.Context, _ bson.ObjectID) (int64, error) { return 5, nil },
		createFn: func(_ context.Context, t *taskmodel.Task) error {
			t.ID = bson.NewObjectID()
			return nil
		},
	}
	projStore := &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return &projectmodel.Project{ID: projectOID, Key: "HERO"}, nil
		},
	}

	svc, _, _ := newTestServiceWithAudit(t, taskStore, projStore)
	result, err := svc.Create(testCtx(), &task.CreateInput{
		ParentTaskID: parentOID.Hex(),
		Title:        "Subtask A",
	})

	require.NoError(t, err)
	assert.Equal(t, "HERO-5", result.Key)
	assert.NotNil(t, result.ParentTaskID)
	assert.Equal(t, parentOID, *result.ParentTaskID)
	assert.Equal(t, projectOID, result.ProjectID)
	assert.Equal(t, 1, result.DependencyOrder) // 1 existing sibling
}

func TestTaskService_Create_Subtask_ParentNotFound(t *testing.T) {
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return nil, task.ErrTaskNotFound
		},
	}

	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})
	_, err := svc.Create(testCtx(), &task.CreateInput{
		ParentTaskID: bson.NewObjectID().Hex(),
		Title:        "Orphan subtask",
	})
	assert.ErrorIs(t, err, task.ErrParentNotFound)
}

// chainStore returns a storage whose tasks form one chain of n levels:
// ids[0] is the root, ids[n-1] the deepest.
func chainStore(n int) (*mockStorage, []bson.ObjectID) {
	ids := make([]bson.ObjectID, n)
	for i := range ids {
		ids[i] = bson.NewObjectID()
	}
	return &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
			for i, x := range ids {
				if x == id {
					t := &taskmodel.Task{ID: id}
					if i > 0 {
						t.ParentTaskID = &ids[i-1]
					}
					return t, nil
				}
			}
			return nil, task.ErrTaskNotFound
		},
	}, ids
}

func TestTaskService_Create_Subtask_NestingPrevented(t *testing.T) {
	store, ids := chainStore(task.MaxTaskDepth)
	svc, _ := newTestService(t, store, &mockProjectStorage{})
	_, err := svc.Create(testCtx(), &task.CreateInput{ParentTaskID: ids[len(ids)-1].Hex(), Title: "Too deep"})
	assert.ErrorIs(t, err, task.ErrSubtaskNesting, "a child of a level-4 task would be level 5")
}

func TestTaskService_Create_Subtask_DepthAllowedBelowLimit(t *testing.T) {
	store, ids := chainStore(task.MaxTaskDepth - 1)
	svc, _ := newTestService(t, store, &mockProjectStorage{})
	parent, _, err := svc.resolveParentAndProject(testCtx(), &task.CreateInput{ParentTaskID: ids[len(ids)-1].Hex()})
	require.NoError(t, err, "a child of a level-3 task is level 4, the limit")
	assert.Equal(t, ids[len(ids)-1], parent.ID)
}

func TestTaskService_Create_Subtask_InheritsProjectID(t *testing.T) {
	parentOID := bson.NewObjectID()
	projectOID := bson.NewObjectID()

	var createdTask *taskmodel.Task
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: parentOID, ProjectID: projectOID}, nil
		},
		findByParentIDFn: func(_ context.Context, _ bson.ObjectID) ([]*taskmodel.Task, error) {
			return nil, nil
		},
		nextNumberFn: func(_ context.Context, _ bson.ObjectID) (int64, error) { return 1, nil },
		createFn: func(_ context.Context, t *taskmodel.Task) error {
			t.ID = bson.NewObjectID()
			createdTask = t
			return nil
		},
	}
	projStore := &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return &projectmodel.Project{ID: projectOID, Key: "TEST"}, nil
		},
	}

	svc, _, _ := newTestServiceWithAudit(t, taskStore, projStore)
	_, err := svc.Create(testCtx(), &task.CreateInput{
		ParentTaskID: parentOID.Hex(),
		Title:        "Child task",
	})

	require.NoError(t, err)
	assert.Equal(t, projectOID, createdTask.ProjectID)
}

func TestTaskService_ListSubtasks(t *testing.T) {
	parentOID := bson.NewObjectID()
	expected := []*taskmodel.Task{
		{ID: bson.NewObjectID(), DependencyOrder: 0},
		{ID: bson.NewObjectID(), DependencyOrder: 1},
	}

	taskStore := &mockStorage{
		findByParentIDFn: func(_ context.Context, _ bson.ObjectID) ([]*taskmodel.Task, error) {
			return expected, nil
		},
	}

	svc, _ := newTestService(t, taskStore, &mockProjectStorage{})
	result, err := svc.ListSubtasks(testCtx(), parentOID.Hex())

	require.NoError(t, err)
	assert.Len(t, result, 2)
}

func TestTaskService_Delete_Parent_CascadesSubtasks(t *testing.T) {
	parentOID := bson.NewObjectID()
	sub1OID := bson.NewObjectID()
	sub2OID := bson.NewObjectID()
	grandOID := bson.NewObjectID()

	deletedIDs := map[bson.ObjectID]bool{}
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: id, ParentTaskID: nil}, nil
		},
		softDeleteFn: func(_ context.Context, id bson.ObjectID) error {
			deletedIDs[id] = true
			return nil
		},
		// sub1 has a child of its own (grandchild of the deleted task).
		findByParentIDFn: func(_ context.Context, pid bson.ObjectID) ([]*taskmodel.Task, error) {
			switch pid {
			case parentOID:
				return []*taskmodel.Task{
					{ID: sub1OID, ParentTaskID: &parentOID},
					{ID: sub2OID, ParentTaskID: &parentOID},
				}, nil
			case sub1OID:
				return []*taskmodel.Task{{ID: grandOID, ParentTaskID: &sub1OID}}, nil
			}
			return nil, nil
		},
	}

	svc, pub := newTestService(t, taskStore, &mockProjectStorage{})
	stopped := map[bson.ObjectID]bool{}
	svc.SetHostedStop(func(_ context.Context, id bson.ObjectID) error { stopped[id] = true; return nil })
	err := svc.Delete(testCtx(), parentOID.Hex())
	require.Equal(t, deletedIDs, stopped)

	require.NoError(t, err)
	assert.True(t, deletedIDs[parentOID])
	assert.True(t, deletedIDs[sub1OID])
	assert.True(t, deletedIDs[sub2OID])
	assert.True(t, deletedIDs[grandOID], "cascade reaches the second level")
	// 1 parent + 2 subtasks + 1 grandchild = 4 events
	assert.Len(t, pub.published, 4)
}

func TestTaskService_Delete_Subtask_NoParentEffect(t *testing.T) {
	parentOID := bson.NewObjectID()
	subtaskOID := bson.NewObjectID()

	deletedIDs := map[bson.ObjectID]bool{}
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: subtaskOID, ParentTaskID: &parentOID}, nil
		},
		softDeleteFn: func(_ context.Context, id bson.ObjectID) error {
			deletedIDs[id] = true
			return nil
		},
	}

	svc, pub := newTestService(t, taskStore, &mockProjectStorage{})
	err := svc.Delete(testCtx(), subtaskOID.Hex())

	require.NoError(t, err)
	assert.True(t, deletedIDs[subtaskOID])
	assert.False(t, deletedIDs[parentOID]) // Parent NOT deleted
	assert.Len(t, pub.published, 1)        // Only subtask event
}

// TestTaskService_AutoComplete_PropagatesUp: finishing the last open task
// at level 3 completes level 2, which completes the root.
func TestTaskService_AutoComplete_PropagatesUp(t *testing.T) {
	rootID, midID := bson.NewObjectID(), bson.NewObjectID()
	tasks := map[bson.ObjectID]*taskmodel.Task{
		rootID: {ID: rootID, Status: "in_progress"},
		midID:  {ID: midID, ParentTaskID: &rootID, Status: "in_progress"},
	}
	store := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) { return tasks[id], nil },
		// Every child of root and mid is done once mid is completed.
		countByParentStatusFn: func(_ context.Context, _ bson.ObjectID, _ string) (int64, error) { return 0, nil },
		updateFn:              func(_ context.Context, t *taskmodel.Task) error { tasks[t.ID] = t; return nil },
	}
	svc, _ := newTestService(t, store, &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return &projectmodel.Project{}, nil
		},
	})
	require.NoError(t, svc.checkParentAutoComplete(testCtx(), midID))
	assert.Equal(t, taskmodel.StatusDone, tasks[midID].Status)
	assert.Equal(t, taskmodel.StatusDone, tasks[rootID].Status, "completion propagates to the root")
}
