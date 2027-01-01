package testtrain_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
)

// There is no store behind them: whoever looked for a job or a plan would panic.
func TestSwitchedOff(t *testing.T) {
	_, err := (&testtrain.Service{Every: time.Millisecond}).Lease(t.Context(), &model.Runner{Status: model.Status{TestJobs: true}}, 0)
	require.ErrorIs(t, err, testtrain.ErrNoJob)

	b := &testtrain.Board{}
	waits, err := b.Unplanned(t.Context(), &taskmodel.Task{Status: taskmodel.StatusReview})
	require.NoError(t, err)
	assert.False(t, waits)
	all, err := b.OfTask(t.Context(), taskID)
	require.NoError(t, err)
	assert.Empty(t, all)
	assert.Nil(t, testtrain.Asker(nil, false))
}

// The train is from before the switch was turned off, and its job failed. The mocks expect no
// read of the jobs or the task, so nothing is said or moved.
func TestLook_SwitchedOff(t *testing.T) {
	s := handedOver(t)
	l := s.looker()
	l.On = false
	s.readsPlan(s.plan())
	step, err := l.Look(t.Context(), "acme", s.train.ID)
	require.NoError(t, err)
	assert.Equal(t, testtrain.Over, step)
	assert.Empty(t, s.comments)
	assert.Zero(t, s.moves)
	assert.Equal(t, []string{shaA}, s.started, "the review waited for it")

	s.train.Stale = true
	s.readsPlan(s.plan())
	_, err = l.Look(t.Context(), "acme", s.train.ID)
	require.NoError(t, err)
	assert.Len(t, s.started, 1, "a replaced commit has no review")
}
