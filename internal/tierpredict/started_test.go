package tierpredict

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
)

type fakeNoter struct{ notes []string }

func (f *fakeNoter) Note(_ context.Context, _, text string) error {
	f.notes = append(f.notes, text)
	return nil
}

// An accepted split on a task whose work has begun creates nothing and says
// why on the task, whatever stage the work is at.
func TestAccept_SkippedWhenWorkHasStarted(t *testing.T) {
	for _, status := range []string{taskmodel.StatusInProgress, taskmodel.StatusReview, taskmodel.StatusDone} {
		t.Run(status, func(t *testing.T) {
			r := newRig(t, longText)
			a := r.proposed(t)
			noter := &fakeNoter{}
			a.Notes = noter
			r.task.Status = status
			require.NoError(t, a.Run(r.ctx, r.in))
			assert.Equal(t, 0, r.tasks.created, "no subtasks")
			assert.Equal(t, StateDropped, r.state(t))
			require.Len(t, noter.notes, 1)
			assert.Contains(t, noter.notes[0], "Tier split skipped")
			assert.Contains(t, noter.notes[0], status)
		})
	}
}

// A task an agent holds counts as started even while its status is todo.
func TestAccept_SkippedWhenAnAgentHoldsTheTask(t *testing.T) {
	r := newRig(t, longText)
	a := r.proposed(t)
	r.task.Claim = &taskmodel.Claim{}
	require.NoError(t, a.Run(r.ctx, r.in))
	assert.Equal(t, 0, r.tasks.created)
	assert.Equal(t, StateDropped, r.state(t))
}

// A todo task still splits: the guard must not block the normal path.
func TestAccept_StillSplitsATodoTask(t *testing.T) {
	r := newRig(t, longText)
	a := r.proposed(t)
	r.task.Status = taskmodel.StatusTodo
	require.NoError(t, a.Run(r.ctx, r.in))
	assert.Equal(t, 2, r.tasks.created)
}

// No question is put to the owner about a task already being built.
func TestRun_NoSplitOfferedWhenWorkHasStarted(t *testing.T) {
	r := newRig(t, longText, `{"split":[{"id":"a","title":"A","tier":"fix","covers":"x"},{"id":"b","title":"B","tier":"infra","covers":"y"}],"reason":"two"}`)
	r.task.Status = taskmodel.StatusInProgress
	require.NoError(t, r.p.Run(r.ctx, r.in))
	tk, _ := r.tasks.GetByID(r.ctx, r.in.TaskID)
	assert.Empty(t, tk.Questions)
	assert.Equal(t, StateDropped, r.state(t))
}
