package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// One write by path reaches review wherever the walk did, also after the task that nobody
// holds went to todo. A refusal names the status the step was asked from.
func TestUpdate_ByPath(t *testing.T) {
	const todo, work, check, review = taskmodel.StatusTodo, taskmodel.StatusInProgress, "testing", taskmodel.StatusReview
	viaTesting := map[string][]string{work: {check}, check: {review}}
	viaTodo := map[string][]string{work: {todo}, todo: {review}}
	noWay := map[string][]string{work: {todo}, todo: {work}}
	for name, tc := range map[string]struct {
		ways   map[string][]string
		unheld bool
		byPath bool
		ok     bool
	}{
		"through testing":          {viaTesting, false, true, true},
		"through testing, unheld":  {viaTesting, true, true, true},
		"through todo":             {viaTodo, false, true, true},
		"through todo, unheld":     {viaTodo, true, true, true},
		"no way at all":            {noWay, true, true, false},
		"one step only is allowed": {viaTesting, true, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			existing := &taskmodel.Task{
				ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Title: "Test", Status: work,
				StatusHistory: []taskmodel.StatusChange{{From: review, To: work}},
			}
			if tc.unheld {
				existing.Status = todo
				existing.StatusHistory = append(existing.StatusHistory, taskmodel.StatusChange{From: work, To: todo, Reason: taskmodel.NobodyHoldsIt})
			}
			projects := &mockProjectStorage{findByIDFn: func(context.Context, bson.ObjectID) (*projectmodel.Project, error) {
				p := projectWithWorkflow(existing.ProjectID)
				p.Settings.StatusWorkflow = &taskmodel.StatusWorkflow{Statuses: []string{todo, work, check, review}, Transitions: tc.ways}
				return p, nil
			}}
			writes := 0
			tasks := &mockStorage{
				findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) { return existing, nil },
				updateFn:   func(context.Context, *taskmodel.Task) error { writes++; return nil },
			}
			svc, _ := newTestService(t, tasks, projects)

			to := review
			_, err := svc.Update(testCtx(), existing.ID.Hex(), &task.UpdateInput{Status: &to, FromWorkStatus: true, ByPath: tc.byPath, HandOverUnreported: true})
			if tc.ok {
				assert.NoError(t, err)
				assert.Equal(t, 1, writes)
				return
			}
			assert.ErrorContains(t, err, "cannot move in_progress → review")
			assert.Zero(t, writes)
		})
	}
}
