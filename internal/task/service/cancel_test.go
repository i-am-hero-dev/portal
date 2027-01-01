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

// cancelFixture returns a service over one task in the given status.
func cancelFixture(t *testing.T, status string) (*TaskService, *taskmodel.Task) {
	t.Helper()
	projectOID := bson.NewObjectID()
	existing := &taskmodel.Task{
		ID: bson.NewObjectID(), ProjectID: projectOID, Title: "Test",
		Status: status, Type: "chore", Priority: "medium",
	}
	projStore := &mockProjectStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*projectmodel.Project, error) {
			return projectWithWorkflow(projectOID), nil
		},
	}
	taskStore := &mockStorage{
		findByIDFn: func(_ context.Context, _ bson.ObjectID) (*taskmodel.Task, error) {
			return existing, nil
		},
		updateFn: func(_ context.Context, _ *taskmodel.Task) error { return nil },
	}
	svc, _ := newTestService(t, taskStore, projStore)
	return svc, existing
}

func ptr(s string) *string { return &s }

func TestTaskService_Cancel_RecordsReason(t *testing.T) {
	// todo → cancelled is not a workflow transition; cancel is allowed anyway.
	svc, existing := cancelFixture(t, taskmodel.StatusTodo)
	got, err := svc.Update(testCtx(), existing.ID.Hex(), &task.UpdateInput{
		Status: ptr("cancelled"), Reason: ptr("  duplicate of HERO-9 "),
	})
	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusCancelled, got.Status)
	assert.Equal(t, "duplicate of HERO-9", got.CancelReason)
	assert.Nil(t, got.CompletedAt)
	require.Len(t, got.StatusHistory, 1)
	assert.Equal(t, "duplicate of HERO-9", got.StatusHistory[0].Reason)
}

func TestTaskService_Cancel_RequiresReason(t *testing.T) {
	for name, reason := range map[string]*string{"missing": nil, "blank": ptr("   ")} {
		t.Run(name, func(t *testing.T) {
			svc, existing := cancelFixture(t, taskmodel.StatusInProgress)
			_, err := svc.Update(testCtx(), existing.ID.Hex(), &task.UpdateInput{Status: ptr("cancelled"), Reason: reason})
			require.ErrorIs(t, err, task.ErrCancelReason)
		})
	}
}

func TestTaskService_Cancel_Reactivate(t *testing.T) {
	// cancelled → todo is outside the workflow too; reactivation clears the reason.
	svc, existing := cancelFixture(t, taskmodel.StatusCancelled)
	existing.CancelReason = "not needed"
	got, err := svc.Update(testCtx(), existing.ID.Hex(), &task.UpdateInput{Status: ptr("todo")})
	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusTodo, got.Status)
	assert.Empty(t, got.CancelReason)
}

func TestTaskService_Cancel_Twice(t *testing.T) {
	svc, existing := cancelFixture(t, taskmodel.StatusCancelled)
	_, err := svc.Update(testCtx(), existing.ID.Hex(), &task.UpdateInput{Status: ptr("cancelled"), Reason: ptr("x")})
	require.ErrorIs(t, err, task.ErrAlreadyCancelled)
}

// The step that a move adds to the history names the verdict it was made for.
func TestTaskService_Update_TheStepNamesItsVerdict(t *testing.T) {
	svc, existing := cancelFixture(t, taskmodel.StatusReview)
	got, err := svc.Update(testCtx(), existing.ID.Hex(), &task.UpdateInput{Status: ptr(taskmodel.StatusInProgress), MovedFor: "k"})
	require.NoError(t, err)
	require.Len(t, got.StatusHistory, 1)
	assert.Equal(t, "k", got.StatusHistory[0].MovedFor)
}
