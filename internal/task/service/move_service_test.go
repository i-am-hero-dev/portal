package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
)

func TestMoveService_SetParent_WritesHistoryLine(t *testing.T) {
	oldP := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-73"}
	newP := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-90"}
	before := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-78", ParentTaskID: &oldP.ID}
	after := &model.Task{ID: before.ID, Key: "DEMO-78", ParentTaskID: &newP.ID}
	tasks := mocks.NewService(t)
	tasks.EXPECT().GetByID(mock.Anything, before.ID.Hex()).Return(before, nil)
	tasks.EXPECT().GetByID(mock.Anything, oldP.ID.Hex()).Return(oldP, nil)
	tasks.EXPECT().GetByID(mock.Anything, newP.ID.Hex()).Return(newP, nil)
	tasks.EXPECT().Update(mock.Anything, before.ID.Hex(), mock.MatchedBy(func(in *task.UpdateInput) bool {
		return in.ParentTaskID != nil && *in.ParentTaskID == newP.ID.Hex()
	})).Return(after, nil)
	notes := &noteRecorder{}

	m, err := service.NewMoveService(tasks, notes, zap.NewNop())
	require.NoError(t, err)
	got, err := m.SetParent(context.Background(), before.ID.Hex(), newP.ID.Hex())
	require.NoError(t, err)
	assert.Equal(t, newP.ID, *got.ParentTaskID)
	assert.Equal(t, []string{"Parent: DEMO-73 → DEMO-90"}, notes.bodies)
	assert.Equal(t, []string{model.CommentSystem}, notes.types)
}

func TestMoveService_SetParent_DetachSaysNone(t *testing.T) {
	oldP := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-73"}
	before := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-78", ParentTaskID: &oldP.ID}
	after := &model.Task{ID: before.ID, Key: "DEMO-78"}
	tasks := mocks.NewService(t)
	tasks.EXPECT().GetByID(mock.Anything, before.ID.Hex()).Return(before, nil)
	tasks.EXPECT().GetByID(mock.Anything, oldP.ID.Hex()).Return(oldP, nil)
	tasks.EXPECT().Update(mock.Anything, before.ID.Hex(), mock.Anything).Return(after, nil)
	notes := &noteRecorder{}

	m, err := service.NewMoveService(tasks, notes, zap.NewNop())
	require.NoError(t, err)
	_, err = m.SetParent(context.Background(), before.ID.Hex(), "")
	require.NoError(t, err)
	assert.Equal(t, []string{"Parent: DEMO-73 → none"}, notes.bodies)
}

func TestMoveService_SetParent_UnchangedWritesNothing(t *testing.T) {
	p := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-73"}
	tk := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-78", ParentTaskID: &p.ID}
	tasks := mocks.NewService(t)
	tasks.EXPECT().GetByID(mock.Anything, tk.ID.Hex()).Return(tk, nil)
	tasks.EXPECT().GetByID(mock.Anything, p.ID.Hex()).Return(p, nil)
	tasks.EXPECT().Update(mock.Anything, tk.ID.Hex(), mock.Anything).Return(tk, nil)
	notes := &noteRecorder{}

	m, err := service.NewMoveService(tasks, notes, zap.NewNop())
	require.NoError(t, err)
	_, err = m.SetParent(context.Background(), tk.ID.Hex(), p.ID.Hex())
	require.NoError(t, err)
	assert.Empty(t, notes.bodies)
}

// A refused move leaves no line of a move in the history.
func TestMoveService_SetParent_RefusedWritesNothing(t *testing.T) {
	p, next := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-73"}, bson.NewObjectID().Hex()
	tk := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-78", ParentTaskID: &p.ID}
	tasks := mocks.NewService(t)
	tasks.EXPECT().GetByID(mock.Anything, tk.ID.Hex()).Return(tk, nil)
	tasks.EXPECT().GetByID(mock.Anything, mock.Anything).Return(p, nil).Maybe()
	tasks.EXPECT().Update(mock.Anything, tk.ID.Hex(), mock.Anything).Return(nil, task.ErrInvalidStatus).Once()

	m, err := service.NewMoveService(tasks, mocks.NewCommentService(t), zap.NewNop())
	require.NoError(t, err)
	_, err = m.SetParent(context.Background(), tk.ID.Hex(), next)
	require.ErrorIs(t, err, task.ErrInvalidStatus)
}
