package reaction

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// A review that may not start yet waits, takes no attempt of its own and starts
// by itself. A newer commit ends the wait.
func TestWorkflow_WaitsForTheBudget(t *testing.T) {
	d := newDesk(tasktier.HoldsBoth)
	d.noStart = &NotNow{Why: "reviews stopped"}
	d.play(t, map[time.Duration]func(){
		9 * time.Hour:                func() { d.noStart = nil },
		9*time.Hour + 20*time.Minute: func() { d.settle(taskmodel.ReviewOK) },
	})
	assert.Equal(t, StateOK, d.r.State)
	assert.Equal(t, []string{"claude-sonnet-5-6"}, d.started, "the first choice, once")
	require.Len(t, d.r.Attempts, 1)
	assert.Empty(t, d.r.Attempts[0].Problem)
	assert.Empty(t, d.told)
	assert.Empty(t, d.comments)

	old := newDesk(tasktier.HoldsBoth)
	old.noStart = &NotNow{Why: "reviews stopped"}
	took := old.play(t, map[time.Duration]func(){time.Hour: func() { old.r.Stale = true }})
	assert.Empty(t, old.started)
	assert.Empty(t, old.comments)
	assert.Less(t, took, 2*time.Hour)
}

// The day budget is used up when the hand-over comes and is back after the
// 24 hours of a codex review would have ended. The wait is not the reviewer's
// time: the session is asked then and has all of it for its verdict.
func TestCodex_TheWaitForTheBudgetIsNotItsTime(t *testing.T) {
	const back = CodexTime + 2*time.Minute
	atLimit := func() *desk {
		d := codexDesk(tasktier.HoldsBoth)
		d.noStart = &NotNow{Why: "reviews stopped"}
		return d
	}
	reset := func(d *desk) func() {
		return func() { d.noStart, d.open = nil, []string{"codex-hosted"} }
	}

	d := atLimit()
	d.play(t, map[time.Duration]func(){
		back:                reset(d),
		back + 23*time.Hour: func() { d.settle(taskmodel.ReviewOK) },
	})
	assert.Equal(t, StateOK, d.r.State)
	require.Len(t, d.r.Attempts, 1)
	assert.Empty(t, d.r.Attempts[0].Problem)
	assert.Len(t, d.asks, 1)
	assert.Empty(t, d.told)

	// Nothing tells the workflow that the budget is back: its next look asks. The
	// 24 hours count from there, not from the last look that the budget stopped.
	const asked = CodexTime + codexLookEvery
	last := atLimit()
	last.untold = map[time.Duration]func(){back: reset(last)}
	last.play(t, map[time.Duration]func(){asked + CodexTime - 2*time.Minute: func() { last.settle(taskmodel.ReviewOK) }})
	assert.Equal(t, StateOK, last.r.State, "a verdict at 48 h 3 min, 23 h 58 min after the ask")
	assert.Empty(t, last.told)

	silent := atLimit()
	silent.untold = map[time.Duration]func(){back: reset(silent)}
	took := silent.play(t, nil)
	assert.Equal(t, StateExpired, silent.r.State, "a reviewer that says nothing still ends it")
	assert.Equal(t, asked+CodexTime, took, "24 hours after the ask")
	assert.Len(t, silent.told, 1)

	// Used up between the last look and the end of its 24 hours.
	late := codexDesk(tasktier.HoldsBoth)
	late.play(t, map[time.Duration]func(){
		CodexTime - time.Minute: func() { late.noStart = &NotNow{Why: "reviews stopped"} },
		back:                    reset(late),
		back + time.Hour:        func() { late.settle(taskmodel.ReviewOK) },
	})
	assert.Equal(t, StateOK, late.r.State)

	old := atLimit()
	took = old.play(t, map[time.Duration]func(){30 * time.Hour: func() { old.r.Stale = true }})
	assert.Equal(t, 30*time.Hour, took, "a newer commit ends the wait")
	assert.Empty(t, old.asks)
	assert.Empty(t, old.told)
}
