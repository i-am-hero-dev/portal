package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHold_GoesBackToWhereItCameFrom(t *testing.T) {
	task := &Task{Status: StatusReview}
	assert.False(t, task.EndHold())
	task.PutOnHold()
	task.PutOnHold()
	assert.Equal(t, [3]string{StatusHold, StatusReview, StatusReview}, [3]string{task.Status, task.HeldFrom, task.WorkStatus()})
	assert.True(t, task.EndHold())
	assert.Equal(t, [2]string{StatusReview, ""}, [2]string{task.Status, task.HeldFrom})

	closed := &Task{Status: StatusDone}
	closed.PutOnHold()
	assert.Equal(t, StatusDone, closed.Status)

	bare := &Task{Status: StatusHold} // from a workflow that had such a status
	assert.True(t, bare.EndHold())
	assert.Equal(t, StatusTodo, bare.Status)
}
