package service_test

import (
	"context"
	"testing"

	servicemocks "iamhero.dev/internal/task/service/mocks"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
)

// A merge moves the checks of each source before it is removed and says on the
// target how many check it now.
func TestMergeService_MovesChecksAndSaysHowMany(t *testing.T) {
	target := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}
	dup := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-2"}
	tasks := struct {
		*mocks.Service
		*servicemocks.CheckMover
	}{mocks.NewService(t), servicemocks.NewCheckMover(t)}
	comments := mocks.NewCommentService(t)
	tasks.Service.EXPECT().GetByID(mock.Anything, target.ID.Hex()).Return(target, nil)
	tasks.Service.EXPECT().GetByID(mock.Anything, dup.ID.Hex()).Return(dup, nil)
	tasks.Service.EXPECT().ListSubtasks(mock.Anything, dup.ID.Hex()).Return(nil, nil)
	comments.EXPECT().MoveToTask(mock.Anything, dup.ID.Hex(), target.ID.Hex(), dup.Key).Return(0, nil).Once()
	moved := tasks.CheckMover.EXPECT().MoveChecks(mock.Anything, dup, target).Return(1, nil).Once()
	tasks.Service.EXPECT().SetTag(mock.Anything, dup.ID.Hex(), "merged-into", target.Key).Return(dup, nil).Once()
	tasks.Service.EXPECT().Delete(mock.Anything, dup.ID.Hex()).Return(nil).NotBefore(moved).Once()
	comments.EXPECT().CreateTyped(mock.Anything, target.ID.Hex(), "Merged DEMO-2 into this task. 1 check(s) now check this task.", model.CommentSystem).Return(&model.Comment{}, nil).Once()

	m, err := service.NewMergeService(tasks, comments, zap.NewNop())
	require.NoError(t, err)
	_, err = m.Merge(context.Background(), target.ID.Hex(), []string{dup.ID.Hex()})
	require.NoError(t, err)
}
