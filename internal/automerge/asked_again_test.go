package automerge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskdomain "iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// A write that found the task changed is tried again, and still is asked again before it:
// what was asked for meanwhile stops the move.
func TestMoveStatusWhile_AsksAgainAfterARefusedWrite(t *testing.T) {
	seen := &taskmodel.Task{ID: bson.NewObjectID(), Status: taskmodel.StatusReview}
	tasks := taskmocks.NewService(t)
	tasks.EXPECT().GetByID(mock.Anything, seen.ID.Hex()).Return(seen, nil).Twice()
	tasks.EXPECT().Update(mock.Anything, seen.ID.Hex(), mock.Anything).Return(nil, taskdomain.ErrTaskChanged).Once()
	reads := 0
	moved, err := TestedTasks{ServiceTasks: ServiceTasks{Tasks: tasks}}.MoveStatusWhile(t.Context(), seen, taskmodel.StatusInProgress, func(context.Context) (bool, error) {
		reads++
		return reads == 1, nil
	})
	require.NoError(t, err)
	assert.False(t, moved)
	assert.Equal(t, 2, reads)
}
