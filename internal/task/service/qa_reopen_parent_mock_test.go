package service_test

import (
	"testing"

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
)

func newReopenService(t *testing.T, store *mocks.Storage) *service.TaskService {
	t.Helper()
	svc, err := service.New(service.Config{Storage: store, ProjectStorage: projectmocks.NewStorage(t), Publisher: eventmocks.NewPublisher(t),
		AuditService: auditmocks.NewService(t), Logger: zap.NewNop()})
	require.NoError(t, err)
	return svc
}

// Both cases write nothing: the mock refuses any write.
func TestReopenDoneParent_NothingToReopen(t *testing.T) {
	for name, c := range map[string]struct {
		parent *model.Task
		err    error
	}{
		"not done": {&model.Task{Status: model.StatusInProgress}, nil},
		"deleted":  {nil, task.ErrTaskNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			store, id := mocks.NewStorage(t), bson.NewObjectID()
			child := &model.Task{ID: bson.NewObjectID(), ParentTaskID: &id}
			store.EXPECT().FindByID(mock.Anything, child.ID).Return(&model.Task{Status: model.StatusTodo}, nil).Maybe()
			store.EXPECT().FindByID(mock.Anything, id).Return(c.parent, c.err).Once()
			require.NoError(t, newReopenService(t, store).ReopenDoneParent(t.Context(), child))
		})
	}
}
