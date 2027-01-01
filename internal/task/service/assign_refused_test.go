package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// A task that waits for a session is not handed to another one until it is taken back, and
// the refusal names who it waits for.
func TestAssign_AnAssignedTaskIsNotHandedOutAgain(t *testing.T) {
	r, now := newStartRig(t), utc.Now()
	r.task.Status = model.StatusTodo
	r.task.Assignment = &model.Assignment{ID: bson.NewObjectID(), SessionID: "s-busy", AssignedAt: now, ExpiresAt: now.Add(time.Hour)}
	r.storage.EXPECT().SetAssignment(mock.Anything, r.task, mock.Anything, mock.Anything, mock.Anything).Return(false, nil).Once()
	_, err := r.s.Assign(r.ctx, r.task.ID.Hex(), task.AssignInput{SessionID: "s-free"})
	require.ErrorIs(t, err, task.ErrAlreadyAssigned)
	assert.Contains(t, err.Error(), "s-busy")
}
