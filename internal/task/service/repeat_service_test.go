package service

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// repeatFixture is a depFixture whose storage can also create tasks.
func repeatFixture(t *testing.T) (*depFixture, *TaskService, *[]*taskmodel.Task) {
	t.Helper()
	f := newDepFixture()
	created := &[]*taskmodel.Task{}
	var num int64 = 10
	ts := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
			got, ok := f.tasks[id]
			if !ok {
				return nil, task.ErrTaskNotFound
			}
			cp := *got
			return &cp, nil
		},
		updateFn: func(_ context.Context, tk *taskmodel.Task) error {
			cp := *tk
			f.tasks[tk.ID] = &cp
			return nil
		},
		createFn: func(_ context.Context, tk *taskmodel.Task) error {
			tk.ID = bson.NewObjectID()
			f.tasks[tk.ID] = tk
			*created = append(*created, tk)
			return nil
		},
		nextNumberFn: func(context.Context, bson.ObjectID) (int64, error) { num++; return num, nil },
		findByParentIDFn: func(_ context.Context, parentID bson.ObjectID) ([]*taskmodel.Task, error) {
			var out []*taskmodel.Task
			for _, tk := range f.tasks {
				if tk.ParentTaskID != nil && *tk.ParentTaskID == parentID {
					out = append(out, tk)
				}
			}
			sort.Slice(out, func(i, j int) bool { return out[i].DependencyOrder < out[j].DependencyOrder })
			return out, nil
		},
		// every subtask counts as done, so a parent check auto-completes
		countByParentStatusFn: func(context.Context, bson.ObjectID, string) (int64, error) { return 0, nil },
	}
	ps := &mockProjectStorage{findByIDFn: func(_ context.Context, id bson.ObjectID) (*projectmodel.Project, error) {
		return projectWithWorkflow(id), nil
	}}
	svc, _ := newTestService(t, ts, ps)
	return f, svc, created
}

func TestTaskService_RepeatingTask_SpawnsNextOnceOnCompletion(t *testing.T) {
	f, svc, created := repeatFixture(t)
	due := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	tk := f.add("HERO-1", "review")
	tk.DueAt = &due
	tk.Tags = []taskmodel.TagPair{{Key: "home"}}

	_, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Repeat: &taskmodel.RepeatRule{Every: 1, Unit: "month"}})
	require.NoError(t, err)

	done, back := "done", "review"
	_, err = svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Status: &done})
	require.NoError(t, err)
	require.Len(t, *created, 1)
	next := (*created)[0]
	assert.Equal(t, "HERO-11", next.Key)
	assert.Equal(t, "todo", next.Status)
	assert.Equal(t, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), next.DueAt.UTC())
	require.NotNil(t, f.tasks[next.ID].Repeat, "rule copied to the next occurrence")
	require.NotNil(t, f.tasks[tk.ID].Repeat.NextID)

	// Reopen and complete again: no second copy.
	_, err = svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Status: &back})
	require.NoError(t, err)
	_, err = svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Status: &done})
	require.NoError(t, err)
	assert.Len(t, *created, 1)
}

func TestTaskService_Repeat_InvalidRuleAndClear(t *testing.T) {
	f, svc, _ := repeatFixture(t)
	tk := f.add("HERO-1", "todo")
	_, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Repeat: &taskmodel.RepeatRule{Every: 1, Unit: "decade"}})
	requireValidation(t, err)

	_, err = svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Repeat: &taskmodel.RepeatRule{Every: 2, Unit: "day"}})
	require.NoError(t, err)
	got, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{ClearRepeat: true})
	require.NoError(t, err)
	assert.Nil(t, got.Repeat)
}
