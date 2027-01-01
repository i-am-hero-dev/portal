package reaction

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// A reviewer that waits hours for the reset of a usage limit is neither replaced
// nor late, and has its whole time after it.
func TestAReviewerAtItsUsageLimitIsNotLate(t *testing.T) {
	d := newDesk(tasktier.HoldsBoth)
	d.play(t, map[time.Duration]func(){
		5 * time.Minute:              func() { d.paused = true },
		4 * time.Hour:                func() { d.paused = false },
		4*time.Hour + 20*time.Minute: func() { d.settle(taskmodel.ReviewOK) },
	})
	assert.Equal(t, []string{"claude-sonnet-5-6"}, d.started)
	assert.Empty(t, d.stopped)
	assert.Equal(t, StateOK, d.r.State)
}

func TestAReviewerIsLateAfterItsUsageLimit(t *testing.T) {
	d := newDesk(tasktier.HoldsBoth)
	took := d.play(t, map[time.Duration]func(){
		5 * time.Minute: func() { d.paused = true },
		4 * time.Hour:   func() { d.paused = false },
	})
	assert.Len(t, d.started, 2)
	assert.InDelta(t, 5*60, took.Minutes(), 5)
}

// A weekly limit: one reviewer from the first day to the last, and few enough looks
// that the history of the workflow has room for them (Temporal ends it at 50,000).
func TestAReviewerWaitsForAWeeklyLimit(t *testing.T) {
	d := newDesk(tasktier.HoldsBoth)
	d.play(t, map[time.Duration]func(){
		5 * time.Minute:                 func() { d.paused = true },
		7 * 24 * time.Hour:              func() { d.paused = false },
		7*24*time.Hour + 30*time.Minute: func() { d.settle(taskmodel.ReviewOK) },
	})
	assert.Len(t, d.started, 1)
	assert.Empty(t, d.stopped)
	assert.Equal(t, StateOK, d.r.State)
	assert.Less(t, d.looks, 1200)
}

func TestCodex_AUsageLimitTakesNoneOfItsDay(t *testing.T) {
	d := codexDesk(tasktier.HoldsBoth, "codex-one")
	d.play(t, map[time.Duration]func(){
		time.Hour:      func() { d.paused = true },
		30 * time.Hour: func() { d.paused = false },
		50 * time.Hour: func() { d.settle(taskmodel.ReviewOK) },
	})
	assert.Len(t, d.asks, 1)
	assert.Equal(t, StateOK, d.r.State)
}
