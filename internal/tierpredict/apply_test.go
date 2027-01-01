package tierpredict_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/tasktier"

	. "iamhero.dev/internal/tierpredict" //nolint:revive // outside the package only to use its mocks
)

// onRead runs f on the 3rd read of any task (load, stillCurrent, apply), which is the moment
// between "the answer is stored on the run" and "the answer is written".
func (r *rig) onRead(f func()) {
	calls := 0
	r.world.onGet = func(string) {
		if calls++; calls == 3 {
			f()
		}
	}
}

// Reads in one run: load (1), stillCurrent (2), apply (3).
func TestRun_OwnerTierBetweenTheCheckAndTheWriteWins(t *testing.T) {
	r := newRig(t, longText, `{"tier":"fix","reason":"x"}`)
	r.onRead(func() {
		r.world.mu.Lock()
		r.world.byID[r.in.TaskID].Tier = &tasktier.Values{Owner: "addition"}
		r.world.mu.Unlock()
	})
	require.NoError(t, r.p.Run(r.ctx, r.in))
	assert.Equal(t, StateDiscarded, r.state(t))
	tk, _ := r.tasks.GetByID(r.ctx, r.in.TaskID)
	assert.Equal(t, "", tk.Tier.Predicted)
	assert.Equal(t, "addition", tk.Tier.Owner)
}

// A newer run wrote while this one was between its check and its write: this
// one must neither overwrite nor clear it.
func TestRun_NewerRunWroteFirstIsNotOverwritten(t *testing.T) {
	r := newRig(t, longText, `{"tier":"fix","reason":"x"}`)
	r.onRead(func() {
		r.world.mu.Lock()
		r.world.byID[r.in.TaskID].Tier = &tasktier.Values{Predicted: "contract", PredictedGen: "g9"}
		r.world.mu.Unlock()
	})
	require.NoError(t, r.p.Run(r.ctx, r.in))
	assert.Equal(t, StateDiscarded, r.state(t))
	assert.Equal(t, "contract", r.predicted(), "the newer prediction stands")
}

func TestRun_NewerRunWroteFirstIsNotClearedBySplit(t *testing.T) {
	r := newRig(t, longText, `{"split":[{"id":"a","title":"A","tier":"fix","covers":"x"},{"id":"b","title":"B","tier":"infra","covers":"y"}],"reason":"two"}`)
	r.onRead(func() {
		r.world.mu.Lock()
		r.world.byID[r.in.TaskID].Tier = &tasktier.Values{Predicted: "contract", PredictedGen: "g9"}
		r.world.mu.Unlock()
	})
	require.NoError(t, r.p.Run(r.ctx, r.in))
	assert.Equal(t, "contract", r.predicted())
	assert.Equal(t, StateDiscarded, r.state(t))
}

// A crash after the answer was stored on the run: the retry writes it from
// the run, without asking the model, and writes it once.
func TestRun_RetryAfterTheAnswerWasStoredDoesNotAskAgain(t *testing.T) {
	r := newRig(t, longText, `{"tier":"fix","reason":"x"}`)
	_, err := r.store.Move(r.ctx, r.in.TaskID, r.in.Gen, []string{StateRunning}, StateApplying, nil)
	require.NoError(t, err)
	r.runs.stored(r.in.TaskID, r.in.Gen).Tier = "infra" // stored with the move in the real store

	require.NoError(t, r.p.Run(r.ctx, r.in))
	require.NoError(t, r.p.Run(r.ctx, r.in)) // delivered twice
	assert.Empty(t, r.llm.asked, "the model is not asked again")
	assert.Equal(t, "infra", r.predicted())
	assert.Equal(t, StateApplied, r.state(t))
	tk, _ := r.tasks.GetByID(r.ctx, r.in.TaskID)
	assert.Len(t, tk.Tier.History, 1, "written once")
}

// A mixed task with no earlier prediction gets the strictest tier of its
// parts, and the history says it was mixed and what it cost.
func TestRun_MixedTaskHistoryEntryNamesTheParts(t *testing.T) {
	r := newRig(t, longText, `{"split":[{"id":"a","title":"A","tier":"fix","covers":"x"},{"id":"b","title":"B","tier":"infra","covers":"y"}],"reason":"two kinds of work"}`)
	require.NoError(t, r.p.Run(r.ctx, r.in))
	assert.Equal(t, StateApplied, r.state(t))
	tk, _ := r.tasks.GetByID(r.ctx, r.in.TaskID)
	require.Len(t, tk.Tier.History, 1)
	assert.Contains(t, tk.Tier.History[0].Reason, "mixed: fix + infra, took the strictest (infra)")
	assert.Contains(t, tk.Tier.History[0].Reason, "10 in / 5 out tokens")
}

// A is stored as applying and stops before its write; B starts (marks the
// task, supersedes A) but has not written yet. A must write nothing, leave no
// history entry and ask no question, even though no newer run has written.
func TestRun_NewerStartBeforeItsWriteStopsTheOlderApplyingRun(t *testing.T) {
	r := newRig(t, longText, `{"split":[{"id":"a","title":"A","tier":"fix","covers":"x"},{"id":"b","title":"B","tier":"infra","covers":"y"}],"reason":"two"}`)
	r.onRead(func() {
		tk, _ := r.tasks.GetByID(r.ctx, r.in.TaskID)
		marked, err := r.p.Tiers.MarkPredictionStarted(r.ctx, tk, "g9")
		require.NoError(t, err)
		require.True(t, marked)
		_, err = r.store.Move(r.ctx, r.in.TaskID, r.in.Gen, []string{StateApplying}, StateSuperseded, nil)
		require.NoError(t, err)
	})
	require.NoError(t, r.p.Run(r.ctx, r.in))
	tk, _ := r.tasks.GetByID(r.ctx, r.in.TaskID)
	assert.Empty(t, tk.Tier.History, "the older run wrote no history")
	assert.Empty(t, tk.Questions, "and asked nothing")
	assert.Equal(t, "", tk.Tier.Predicted)
}
