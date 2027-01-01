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

// The workflow has no step from todo to review: only the merge of a task nobody holds may
// hand over from that todo, as a step from the status the work left it in.
func TestUpdate_FromWorkStatus(t *testing.T) {
	for name, fromWork := range map[string]bool{"the merge": true, "anybody else": false} {
		existing := &taskmodel.Task{
			ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Title: "Test", Status: taskmodel.StatusTodo,
			StatusHistory: []taskmodel.StatusChange{
				{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress},
				{From: taskmodel.StatusInProgress, To: taskmodel.StatusTodo, Reason: taskmodel.NobodyHoldsIt},
			},
		}
		projects := &mockProjectStorage{findByIDFn: func(context.Context, bson.ObjectID) (*projectmodel.Project, error) {
			return projectWithWorkflow(existing.ProjectID), nil
		}}
		tasks := &mockStorage{
			findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) { return existing, nil },
			updateFn:   func(context.Context, *taskmodel.Task) error { return nil },
		}
		svc, _ := newTestService(t, tasks, projects)

		review := taskmodel.StatusReview
		_, err := svc.Update(testCtx(), existing.ID.Hex(), &task.UpdateInput{Status: &review, FromWorkStatus: fromWork, HandOverUnreported: true})
		assert.Equal(t, fromWork, err == nil, "%s: %v", name, err)
	}
}
