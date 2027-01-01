package tierpredict_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/llm"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"

	. "iamhero.dev/internal/tierpredict" //nolint:revive // outside the package only to use its mocks
)

// passes makes n sweeps a day apart and does what the waiter does with each
// started run: predict, and drop the run when the model cannot be used.
func (r *sweepRig) passes(t *testing.T, n int, model llm.Client) {
	t.Helper()
	p := &Predictor{Tiers: r.tiers.mock, Tasks: r.taskSvc, Store: r.store, LLM: model, Log: zap.NewNop()}
	for range n {
		for _, run := range r.runs.runs {
			run.StartedAt = run.StartedAt.Add(-25 * time.Hour)
		}
		from := len(r.tc.started)
		require.NoError(t, r.sweeper.Run(r.ctx))
		for _, in := range r.tc.started[from:] {
			if in, ok := in.(Input); ok {
				if err := p.Run(r.ctx, in); err != nil {
					require.NoError(t, p.Dropped(r.ctx, in, err.Error()))
				}
			}
		}
	}
}

func newLimitRig(t *testing.T, replies ...string) (*sweepRig, *script) {
	t.Helper()
	r := newSweepRig(t, 1)
	r.tiers.set = tasktier.Builtin()
	return r, newScript(t, append(replies, "")...)
}

const unknownTier = `{"tier":"cicd","reason":"a pipeline"}`

// An answer that stays invalid is asked for once: the same text gets the same
// answer. A new text or a new tier set is asked about again, once.
func TestSweep_InvalidAnswerIsNotAskedAgainForTheSameTask(t *testing.T) {
	r, model := newLimitRig(t)
	model.replies = []string{unknownTier}
	r.passes(t, 32, model.mock)
	assert.Len(t, model.asked, Attempts, "one run")
	why, err := r.sweeper.Starter.WhyNone(r.ctx, r.tasks[0].ID.Hex())
	require.NoError(t, err)
	assert.Contains(t, why, "stayed invalid")
	assert.Contains(t, why, NoMoreTries)

	r.tiers.reading = true
	r.passes(t, 3, model.mock)
	r.tiers.reading = false
	r.passes(t, 3, model.mock)
	assert.Len(t, model.asked, Attempts, "an unread tier file is no change")

	r.tasks[0].Description += " and the gate"
	r.passes(t, 32, model.mock)
	assert.Len(t, model.asked, 2*Attempts, "the text changed")

	r.tiers.set = r.tiers.set[:len(r.tiers.set)-1]
	r.passes(t, 32, model.mock)
	assert.Len(t, model.asked, 3*Attempts, "the tier set changed")

	// The owner's PREDICT AGAIN is not held by the limit.
	require.NoError(t, r.sweeper.Starter.Predict(tenant.Set(r.ctx, "u1"), r.tasks[0]))
	assert.Equal(t, StateRunning, r.latest(t).State)
}

// A model that is down is tried a fixed number of times, then only after a change.
func TestSweep_FailuresAreTriedAFixedNumberOfTimes(t *testing.T) {
	r, model := newLimitRig(t)
	model.down = errors.New("overloaded")
	r.passes(t, 32, model.mock)
	assert.Len(t, r.runs.runs, 1+MaxRetries)
	assert.Len(t, model.asked, 1+MaxRetries)
	assert.Contains(t, r.latest(t).WhyNone(), NoMoreTries)

	model.replies, model.asked, model.down = []string{`{"tier":"fix","reason":"small"}`}, nil, nil
	r.tasks[0].Title = "Paint the gate"
	r.passes(t, 1, model.mock)
	assert.Len(t, model.asked, 1)
	assert.Equal(t, StateApplied, r.latest(t).State)
}

// Runs that never finish are limited too, and the last one ends with a reason.
func TestSweep_StuckRunsAreLimited(t *testing.T) {
	r := newSweepRig(t, 1)
	for range 32 {
		require.NoError(t, r.sweeper.Run(r.ctx))
		r.latest(t).StartedAt = utc.Now().Add(-25 * time.Hour)
	}
	assert.Len(t, r.runs.runs, 1+MaxRetries)
	assert.Equal(t, StateDropped, r.latest(t).State)
	assert.Contains(t, r.latest(t).WhyNone(), "did not finish")
}

// A mixed task that no single tier fits is read again only after a change.
func TestSweep_NoSingleTierIsReadAgainAfterAChange(t *testing.T) {
	r, model := newLimitRig(t)
	r.passes(t, 1, model.mock)
	run := r.latest(t)
	run.State, run.Final, run.Note = StateApplied, false, ""
	asked := len(model.asked)
	r.passes(t, 5, model.mock)
	assert.Len(t, model.asked, asked)
	r.tasks[0].Title = "Paint the gate"
	r.passes(t, 1, model.mock)
	assert.Greater(t, len(model.asked), asked)
}
