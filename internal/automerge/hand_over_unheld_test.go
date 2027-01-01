package automerge

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
)

// The merge hands over in one write: a failed one leaves nothing half done, and a hold that
// ends into todo under it is no decision about the task, unlike a move of somebody.
func TestHandOverMerged_NobodyHeldIt(t *testing.T) {
	unheld := taskmodel.StatusChange{From: taskmodel.StatusInProgress, To: taskmodel.StatusTodo, Reason: taskmodel.NobodyHoldsIt}
	parked := taskmodel.StatusChange{From: taskmodel.StatusInProgress, To: taskmodel.StatusTodo}
	moved := func(w *world, c taskmodel.StatusChange) func() {
		return func() {
			w.tasks.task.Status, w.tasks.task.StatusHistory = c.To, append(w.tasks.task.StatusHistory, c)
		}
	}
	for name, tc := range map[string]struct {
		meanwhile *taskmodel.StatusChange
		moves     []string
	}{
		"nothing between":       {nil, []string{taskmodel.StatusReview}},
		"the hold ends":         {&unheld, []string{taskmodel.StatusReview}},
		"somebody puts to todo": {&parked, nil},
	} {
		w := newWorld(t, taskmodel.StatusInProgress)
		seen, err := w.tasks.Get(t.Context(), w.tasks.task.ID)
		require.NoError(t, err)
		if tc.meanwhile != nil {
			w.tasks.moving = moved(w, *tc.meanwhile)
		}
		require.NoError(t, w.act.handOverMerged(t.Context(), seen), name)
		assert.Equal(t, tc.moves, w.tasks.moves, name)
	}

	w := newWorld(t, taskmodel.StatusInProgress)
	moved(w, unheld)()
	w.tasks.refuse = []error{errors.New("mongo down")}
	seen, err := w.tasks.Get(t.Context(), w.tasks.task.ID)
	require.NoError(t, err)
	require.Error(t, w.act.handOverMerged(t.Context(), seen))
	require.NoError(t, w.act.handOverMerged(t.Context(), seen))
	assert.Equal(t, []string{taskmodel.StatusReview}, w.tasks.moves, "the retry")
}
