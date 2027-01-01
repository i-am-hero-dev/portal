package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// HERO-131: closing a task with open subtasks needs CloseWithOpenSubtasks.
func TestTaskService_Update_DoneWithOpenSubtasksNeedsConfirm(t *testing.T) {
	parentOID, projectOID := bson.NewObjectID(), bson.NewObjectID()
	parent := &taskmodel.Task{ID: parentOID, Key: "P-1", Status: taskmodel.StatusReview, ProjectID: projectOID}
	subs := []*taskmodel.Task{
		{Key: "P-2", Status: taskmodel.StatusDone},
		{Key: "P-3", Status: taskmodel.StatusTodo},
		{Key: "P-4", Status: taskmodel.StatusCancelled},
		{Key: "P-5", Status: taskmodel.StatusInProgress},
	}
	store := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			cp := *parent
			return &cp, nil
		},
		findByParentIDFn: func(_ context.Context, _ bson.ObjectID) ([]*taskmodel.Task, error) { return subs, nil },
		updateFn:         func(_ context.Context, _ *taskmodel.Task) error { return nil },
	}
	proj := &mockProjectStorage{findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
		return &projectmodel.Project{ID: projectOID, Key: "P"}, nil
	}}
	svc, _, _ := newTestServiceWithAudit(t, store, proj)
	done := taskmodel.StatusDone

	_, err := svc.Update(testCtx(), parentOID.Hex(), &task.UpdateInput{Status: &done})
	var open *task.OpenSubtasksError
	require.True(t, errors.As(err, &open), "got %v", err)
	assert.Equal(t, []string{"P-3", "P-5"}, open.Keys, "done and cancelled subtasks do not count")
	assert.Equal(t, "2 subtask(s) still open: P-3, P-5", err.Error())
	assert.Equal(t, 409, errx.HTTPStatus(err))

	got, err := svc.Update(testCtx(), parentOID.Hex(), &task.UpdateInput{Status: &done, CloseWithOpenSubtasks: true})
	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusDone, got.Status)

	subs = subs[:1] // only a done subtask left
	_, err = svc.Update(testCtx(), parentOID.Hex(), &task.UpdateInput{Status: &done})
	require.NoError(t, err, "all subtasks closed: no question")
}
