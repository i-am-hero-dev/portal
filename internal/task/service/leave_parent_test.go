package service

import (
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// Closing a subtask looks at whether its parent is complete, unless the caller leaves the
// parent: nobody checked the closing rule for that one.
func TestTaskService_LeaveParent(t *testing.T) {
	parent, done := bson.NewObjectID(), taskmodel.StatusDone
	child := &taskmodel.Task{ID: bson.NewObjectID(), ParentTaskID: &parent, Status: done}
	for name, leave := range map[string]bool{"left": true, "looked at": false} {
		t.Run(name, func(t *testing.T) {
			store := taskmocks.NewStorage(t)
			if !leave {
				store.EXPECT().CountByParentAndStatus(mock.Anything, parent, mock.Anything).Return(0, task.ErrTaskNotFound).Once()
			}
			s := &TaskService{storage: store, log: zap.NewNop()}
			s.settleParentAfterStatus(testCtx(), child, &task.UpdateInput{Status: &done, LeaveParent: leave}, taskmodel.StatusReview)
		})
	}
}
