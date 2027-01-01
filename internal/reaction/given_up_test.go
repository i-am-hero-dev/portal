package reaction

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

func givenUpAt(minute int) time.Time { return time.Date(2026, 1, 2, 3, minute, 0, 0, time.UTC) }

func givenUpSaid(minute int, author, verdict, sha string) *taskmodel.Comment {
	return &taskmodel.Comment{CreatedAt: givenUpAt(minute), AuthorID: "t#" + author, Review: &taskmodel.Review{Verdict: verdict, SHA: sha}}
}

func givenUpHandOver(minute int, shas ...string) *taskmodel.Comment {
	c := &taskmodel.Comment{CreatedAt: givenUpAt(minute), Report: &taskmodel.Report{}}
	for _, s := range shas {
		c.Report.Commits = append(c.Report.Commits, taskmodel.CommitRef{SHA: s})
	}
	return c
}

// Nobody gave the check of a commit that was then sent back: the ok on the fix closes the
// task. A check that still runs, a fix that was sent back too and a review for security
// keep it open.
func TestHoldsClose_TheFixOfABackAfterACheckThatNobodyGave(t *testing.T) {
	const ok, back = taskmodel.ReviewOK, taskmodel.ReviewBack
	for name, tc := range map[string]struct {
		review, state, onFix, holds string
	}{
		"nobody gave it, the fix has its ok":  {tasktier.ReviewCheck, StateFailed, ok, ""},
		"it ran out of time, the same":        {tasktier.ReviewCheck, StateExpired, ok, ""},
		"it still runs":                       {tasktier.ReviewCheck, StateRequested, ok, "is not done yet"},
		"the fix was sent back too":           {tasktier.ReviewCheck, StateFailed, back, "got no reviewer"},
		"nobody gave the review for security": {tasktier.ReviewSecurity, StateFailed, ok, "got no reviewer"},
	} {
		t.Run(name, func(t *testing.T) {
			said := spoken{givenUpHandOver(9, shaA), givenUpSaid(31, "codex-1", back, shaA), givenUpHandOver(35, shaA, shaB), givenUpSaid(40, "codex-1", tc.onFix, shaB)}
			r, ended := rec(shaA, tc.state), givenUpAt(30)
			r.Review, r.CreatedAt, r.EndedAt = tc.review, givenUpAt(10), &ended
			g, _ := gateOf(&world{noted: taskmodel.ReportedCommits(said)}, r)
			g.Said = said
			why, err := g.HoldsClose(t.Context(), demoTask())
			require.NoError(t, err)
			assert.Equal(t, tc.holds == "", why == "", why)
			assert.Contains(t, why, tc.holds)
		})
	}
}

// Codex said ok before its review of the tier was given up, or a back that names no commit
// ended that ok: neither the close nor the merge counts it. An ok of Codex after it does.
func TestGates_AnOKOfCodexFromBeforeItsReviewWasGivenUp(t *testing.T) {
	const ok, back = taskmodel.ReviewOK, taskmodel.ReviewBack
	early := givenUpSaid(15, "codex-1", ok, shaA)
	for name, tc := range map[string]struct {
		said  spoken
		holds bool
	}{
		"said before":                         {spoken{early}, true},
		"said again since":                    {spoken{early, givenUpSaid(40, "codex-1", ok, shaA)}, false},
		"another model after a nameless back": {spoken{givenUpSaid(35, "codex-1", ok, shaA), givenUpSaid(41, "s1", back, ""), givenUpSaid(42, "s1", ok, shaA)}, true},
		"Codex after that":                    {spoken{givenUpSaid(41, "s1", back, ""), givenUpSaid(42, "s1", ok, shaA), givenUpSaid(43, "codex-1", ok, shaA)}, false},
	} {
		t.Run(name, func(t *testing.T) {
			said := append(spoken{givenUpHandOver(9, shaA)}, tc.said...)
			r, ended := rec(shaA, StateExpired), givenUpAt(30)
			r.Review, r.CreatedAt, r.EndedAt = tasktier.ReviewCodex, givenUpAt(10), &ended
			g, _ := gateOf(&world{noted: taskmodel.ReportedCommits(said)}, r)
			g.Said = said
			why, err := g.HoldsClose(t.Context(), demoTask())
			require.NoError(t, err)
			assert.Equal(t, tc.holds, why != "", why)
		})
	}
	r, ended := rec(shaA, StateExpired), givenUpAt(30)
	r.Review, r.EndedAt = tasktier.ReviewCodex, &ended
	g, _ := gateOf(&world{}, r)
	for at, holds := range map[time.Time]bool{givenUpAt(15): true, givenUpAt(40): false} {
		h, err := g.MergeHold(t.Context(), demoTask(), "acme/shop", shaA, &Accepted{At: at, CodexAt: at})
		require.NoError(t, err)
		assert.Equal(t, holds, h.Why != "", h.Why)
	}
}
