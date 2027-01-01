//go:build integration

package storage_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
)

// The epic was closed by its last subtask during the walk and the hub stopped before the mark:
// the filing opens it, and the new defect is its subtask.
func TestFile_ANewDefectOpensADoneEpic(t *testing.T) {
	r := newFilerRig(t)
	r.done(r.child)
	require.Equal(t, taskmodel.StatusDone, r.epicNow().Status)
	rd := r.round(model.StateFound, found(model.KindDefect, "empty-list"))

	_, err := r.file(rd.ID)

	require.NoError(t, err)
	epic := r.epicNow()
	assert.Equal(t, taskmodel.StatusInProgress, epic.Status)
	assert.True(t, slices.ContainsFunc(epic.StatusHistory, func(c taskmodel.StatusChange) bool { return c.Reason == tasksvc.ReasonQAFindings }))
	assert.Len(t, r.defects(), 1)
	assert.False(t, r.stored(rd.ID).MarkOwed)
}

// A found round without a record to file still owes its mark, and the scan finds it. A parked
// defect blocks the epic that its other subtasks closed; a cancelled one does not.
func TestFile_AFoundRoundWithNothingToFileOwesItsMark(t *testing.T) {
	for status, want := range map[string]string{taskmodel.StatusSomeday: taskmodel.StatusInProgress, taskmodel.StatusCancelled: taskmodel.StatusDone} {
		t.Run(status, func(t *testing.T) {
			r := newFilerRig(t)
			first := r.round(model.StateFound, found(model.KindDefect, "empty-list"))
			_, err := r.file(first.ID)
			require.NoError(t, err)
			r.move(r.defects()[0], status)
			r.done(r.child)
			require.Equal(t, taskmodel.StatusDone, r.epicNow().Status)
			rd := r.round(model.StateFound)

			waiting, err := r.rounds.Waiting(r.ctx, 10)
			require.NoError(t, err)
			assert.True(t, slices.ContainsFunc(waiting, func(w model.Round) bool { return w.ID == rd.ID }))
			_, err = r.file(rd.ID)

			require.NoError(t, err)
			assert.Equal(t, want, r.epicNow().Status)
			waiting, err = r.rounds.Waiting(r.ctx, 10)
			require.NoError(t, err)
			assert.False(t, slices.ContainsFunc(waiting, func(w model.Round) bool { return w.ID == rd.ID }))
		})
	}
}
