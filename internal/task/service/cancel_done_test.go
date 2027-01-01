package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// The reason of a cancel stays with the task until it leaves cancelled, also
// when it is closed as done.
func TestCancelReason_GoesWithADirectClose(t *testing.T) {
	b := newBoard(t)
	ctx := as(alice)
	x := b.child(ctx, b.svc, b.project(alice).ID.Hex(), nil, "The task")
	why, status := "duplicate", model.StatusCancelled
	_, err := b.svc.Update(ctx, x.ID.Hex(), &task.UpdateInput{Status: &status, Reason: &why})
	assert.NoError(t, err)
	assert.Equal(t, "duplicate", b.read(x.ID).CancelReason)

	why, status = "It was finished in the other task", model.StatusDone
	_, err = b.svc.Update(ctx, x.ID.Hex(), &task.UpdateInput{Status: &status, Reason: &why, CloseDirect: true})
	assert.NoError(t, err)
	got := b.read(x.ID)
	assert.Equal(t, model.StatusDone, got.Status)
	assert.Empty(t, got.CancelReason)
}
