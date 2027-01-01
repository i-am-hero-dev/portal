package service

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/runner/model"
)

// eachWay runs f for the work of both models, on the default branch and in a pull
// request, with the setting on and off.
func eachWay(t *testing.T, f func(t *testing.T, w *dispatchWorld, pr int)) {
	for _, author := range []string{"claude-opus-5-6", reaction.CodexModel} {
		for place, pr := range map[string]int{"main": 0, "pull request": 7} {
			for _, every := range []bool{true, false} {
				t.Run(author+" on "+place+", setting "+strconv.FormatBool(every), func(t *testing.T) { f(t, newDispatchWorld(t, author, every), pr) })
			}
		}
	}
}

// oneHosted: one hosted review of the fix was started, by the other model and out of
// the budget of the reviews, and none of the older kind.
func (w *dispatchWorld) oneHosted() {
	w.t.Helper()
	r := w.oneStart()
	require.Len(w.t, w.stored, 1)
	a := w.stored[0].Last()
	assert.Equal(w.t, r.CommitReview.ReviewID, a.RunID, "the verdict answers this attempt")
	assert.Equal(w.t, r.ReviewerID(), a.Session)
}

// oneStart is oneHosted, whoever asked for the review.
func (w *dispatchWorld) oneStart() *model.Run {
	w.t.Helper()
	assert.Zero(w.t, w.checks, "no run of the older kind")
	require.Len(w.t, w.runs, 1)
	r := w.runs[0]
	require.NotNil(w.t, r.CommitReview)
	assert.Equal(w.t, fixSHA, r.CommitReview.SHA)
	assert.Equal(w.t, []string{"DEMO-1"}, r.ReviewTasks)
	assert.Equal(w.t, 1, w.plan.taken)
	assert.Contains(w.t, w.budgets, w.task.ProjectID)
	if w.author == reaction.CodexModel {
		assert.Equal(w.t, model.SessionPipeline, r.Pipeline)
		assert.Regexp(w.t, "^claude-", r.CommitReview.Model)
	} else {
		assert.Equal(w.t, model.CodexPipeline, r.Pipeline)
		assert.Empty(w.t, r.CommitReview.Model)
		require.NotNil(w.t, r.CommitReview.Earlier)
		assert.Equal(w.t, backSHA, r.CommitReview.Earlier.SHA, "it checks the fix of its own back")
	}
	require.NotNil(w.t, w.task.ReviewHold)
	assert.Equal(w.t, r.CommitReview.ReviewID, w.task.ReviewHold.ID, "it has the place of the reviewer")
	assert.Equal(w.t, r.ReviewerID(), w.task.ReviewHold.SessionID)
	return r
}

func TestDispatch_AFixWithoutAHandOver(t *testing.T) {
	eachWay(t, func(t *testing.T, w *dispatchWorld, pr int) {
		w.push(pr, map[time.Duration]func(){2 * time.Minute: func() { assert.Empty(t, w.runs, "a hand-over may still come") }})
		w.oneHosted()
	})
}

func TestDispatch_AHandOverWithinTheGrace(t *testing.T) {
	eachWay(t, func(t *testing.T, w *dispatchWorld, pr int) {
		w.push(pr, map[time.Duration]func(){time.Minute: func() {
			w.handOver()
			assert.Len(t, w.runs, 1, "it answers a back, so it waits for no setting and no timer")
		}})
		w.oneHosted()
	})
}
