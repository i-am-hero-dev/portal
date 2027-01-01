package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent/service"
	taskdomain "iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// An agent writes the task between the read and the write of a snooze: it keeps
// its text, and the snooze is written all the same.
func TestSnoozeTask_KeepsWhatAnAgentWrote(t *testing.T) {
	staleAt := utc.Now()
	stored := model.Task{ID: bson.NewObjectID(), TenantID: "acme", Status: model.StatusTodo, StaleAt: &staleAt}
	store := mocks.NewStorage(t)
	store.EXPECT().FindByID(mock.Anything, stored.ID).RunAndReturn(func(context.Context, bson.ObjectID) (*model.Task, error) {
		got := stored
		return &got, nil
	})
	store.EXPECT().ClearStale(mock.Anything, stored.ID).Return(nil)
	store.EXPECT().Update(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *model.Task) error {
		stored.Description, stored.Rev = "from the agent", stored.Rev+1
		return taskdomain.ErrTaskChanged
	}).Once()
	store.EXPECT().Update(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, x *model.Task) error {
		stored = *x
		return nil
	}).Once()

	svc := service.NewStaleDetectionService(service.StaleDetectionConfig{TaskStorage: store, Logger: zap.NewNop()})
	require.NoError(t, svc.SnoozeTask(context.Background(), stored.ID.Hex()))
	require.Equal(t, "from the agent", stored.Description)
	require.Equal(t, "snoozed", stored.StatusHistory[len(stored.StatusHistory)-1].Reason)
}
