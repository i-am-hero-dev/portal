//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// A person closed the epic over the findings of a round: the filing of that round moves a
// carried defect back and leaves the epic done. A subtask that a person opens, and a later
// round, reopen it as before.
func TestReopenForQA_AConfirmedEpicStaysDone(t *testing.T) {
	r := newFilerRig(t)
	defect := found(model.KindDefect, "empty-list")
	_, err := r.file(r.round(model.StateFound, defect).ID)
	require.NoError(t, err)
	bug := r.defects()[0]
	r.done(bug)
	r.done(r.child)
	rd := r.again(defect)
	r.confirm(rd)
	require.Equal(t, taskmodel.StatusDone, r.epicNow().Status)

	_, err = r.file(rd.ID)
	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusTodo, r.now(bug).Status)
	assert.Equal(t, taskmodel.StatusDone, r.epicNow().Status)

	r.move(r.child, taskmodel.StatusReview)
	assert.Equal(t, taskmodel.StatusInProgress, r.epicNow().Status, "a person's reopen")

	r.done(bug)
	r.done(r.child)
	require.Equal(t, taskmodel.StatusDone, r.epicNow().Status)
	_, err = r.file(r.again(defect).ID)
	require.NoError(t, err)
	assert.Equal(t, taskmodel.StatusInProgress, r.epicNow().Status, "a later round")
}

// confirm records on the done epic that a person closed it over the findings of the round.
func (r *filerRig) confirm(rd *model.Round) {
	r.t.Helper()
	_, written, err := task.EditStored(r.ctx, r.tasks, r.epic.ID, func(e *taskmodel.Task) (bool, error) {
		e.ConfirmQARounds(rd.ID)
		return true, nil
	})
	require.NoError(r.t, err)
	require.True(r.t, written)
}
