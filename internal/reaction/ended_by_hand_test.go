package reaction

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// Somebody ends the attempt of a hosted Claude from outside. The workflow notices at its
// next look, stops what still runs and starts the second reviewer.
func TestReviewer_AnAttemptEndedByHand(t *testing.T) {
	end := func(d *desk) {
		ok, err := d.EndAttempt(t.Context(), d.r.ID, d.r.Last().RunID, "somebody ended its review")
		require.NoError(t, err)
		require.True(t, ok)
	}
	t.Run("while it reads", func(t *testing.T) {
		d := newDesk(tasktier.HoldsBoth)
		took := d.play(t, map[time.Duration]func(){
			5 * time.Minute:  func() { end(d) },
			10 * time.Minute: func() { d.settle(taskmodel.ReviewOK) },
		})
		assert.Equal(t, []string{"claude-sonnet-5-6", "claude-fable-5-2"}, d.started)
		assert.Contains(t, d.stopped, d.r.Attempts[0].RunID)
		assert.Less(t, took, 15*time.Minute, "nobody waits for the first one to run out of time")
	})
	t.Run("the second one too", func(t *testing.T) {
		d := newDesk(tasktier.HoldsBoth)
		d.play(t, map[time.Duration]func(){5 * time.Minute: func() { end(d) }, 10 * time.Minute: func() { end(d) }})
		assert.Equal(t, StateFailed, d.r.State)
		assert.Len(t, d.started, 2)
	})
	t.Run("before a repeated start", func(t *testing.T) {
		d := newDesk(tasktier.HoldsBoth)
		v := &Reviewer{Records: d, Authors: d, Runs: d}
		d.noStart = errors.New("no answer")
		_, err := v.Begin(t.Context(), d.r.ID, 0)
		require.Error(t, err)
		end(d)
		d.noStart = nil
		step, err := v.Begin(t.Context(), d.r.ID, 0)
		require.NoError(t, err)
		assert.Equal(t, Dead, step.Outcome)
		assert.Empty(t, d.started, "its verdict would change nothing")
	})
}
