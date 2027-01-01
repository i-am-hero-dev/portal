package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	auditmocks "iamhero.dev/internal/audit/mocks"
	eventmocks "iamhero.dev/internal/event/mocks"
	projectmocks "iamhero.dev/internal/project/mocks"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
	rowmocks "iamhero.dev/internal/task/service/mocks"
)

// The rows of the subtask list are one light read where the storage has it.
func TestSubtaskRows_OneLightRead(t *testing.T) {
	parent := bson.NewObjectID()
	want := []*model.Task{{ID: bson.NewObjectID(), Title: "A step"}}
	light := rowmocks.NewSubtaskRowStorage(t)
	light.EXPECT().FindSubtaskRows(mock.Anything, parent).Return(want, nil).Once()
	svc, err := service.New(service.Config{
		Storage: struct {
			task.Storage
			*rowmocks.SubtaskRowStorage
		}{mocks.NewStorage(t), light},
		ProjectStorage: projectmocks.NewStorage(t), Publisher: eventmocks.NewPublisher(t),
		AuditService: auditmocks.NewService(t), Logger: zap.NewNop(),
	})
	require.NoError(t, err)

	got, err := svc.SubtaskRows(as(alice), parent.Hex())
	require.NoError(t, err)
	assert.Equal(t, want, got)
	_, err = svc.SubtaskRows(as(alice), "no id")
	require.ErrorIs(t, err, task.ErrTaskNotFound)
}
