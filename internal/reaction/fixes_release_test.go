package reaction

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/tasktier"
)

// A fix on main that no report names is read for the release alone. Whatever became of
// that review, a later hand-over of other work neither makes it hold the task nor takes it
// for a review of that work.
func TestAFixForTheReleaseAloneBesideAHandOver(t *testing.T) {
	for _, state := range []string{StateRequested, StateFailed, StateExpired, StateOK} {
		for name, set := range map[string]func(w *pushedWorld) string{
			"an older commit of main": func(w *pushedWorld) string { return shaA },
			"the fix itself":          func(w *pushedWorld) string { return shaB },
			"the pull request": func(w *pushedWorld) string {
				w.openPR(shaC)
				w.apart = []string{shaC}
				return shaC
			},
		} {
			t.Run(name+", "+state, func(t *testing.T) {
				w := newPushedWorld(t)
				w.onMain(shaB, "fix: rounding (DEMO-1)")
				w.look(mainPush(shaB))
				require.Len(t, w.stored, 1)
				fix := w.stored[0]
				require.True(t, fix.ForRelease)
				fix.State = state
				handed := set(w)
				w.handOver(handed)
				assert.False(t, fix.Stale, "the release waits for it")
				assert.Equal(t, tasktier.HoldsNone, fix.Holds)
				require.Len(t, w.stored, 2)
				assert.Equal(t, handed, w.stored[1].SHA, "the work has a review of its own")
				assert.False(t, w.stored[1].ForRelease)
				assert.True(t, w.stored[1].HoldsMerge())
				w.stored[1].State = StateOK
				why, err := (&Gate{Records: w.world, Plan: w.planner()}).HoldsClose(t.Context(), w.task)
				require.NoError(t, err)
				assert.Empty(t, why, "nor does it hold the close")
			})
		}
	}
}

// One look finds such a fix and the new end of the task's own pull request: the second
// answers the back and does not end the review of the first.
func TestAFixForTheReleaseAloneBesideAPullRequest(t *testing.T) {
	w := newPushedWorld(t)
	w.openPR(shaC)
	w.apart = []string{shaC}
	w.github[7] = deliverymodel.Live{SHA: shaC, State: deliverymodel.PROpen}
	old := &Record{TaskID: w.task.ID, Repo: "acme/shop", SHA: shaA, Review: tasktier.ReviewCodex, AnyModel: true, Holds: tasktier.HoldsBoth, State: StateBack}
	w.stored = []*Record{old}
	p := w.planner()
	p.GitHub = w
	open, err := p.PlanFixes(t.Context(), w.task, "alice", []Fix{{Repo: "acme/shop", SHA: shaB, Commits: []string{shaB}}, {Repo: "acme/shop", SHA: shaC, PR: 7, Commits: []string{shaC}}})
	require.NoError(t, err)
	require.Len(t, open, 2)
	assert.False(t, open[0].Stale)
	assert.Equal(t, tasktier.HoldsNone, open[0].Holds)
	assert.True(t, open[1].HoldsMerge())
}

// A push replaced the head whose review holds the close, and the new one was merged without
// a report. The review still holds: nobody has read what took its place.
func TestHoldsClose_AReplacedHeadStillHolds(t *testing.T) {
	for _, state := range []string{StateRequested, StateFailed, StateBack} {
		pr := openPR(1, shaB)
		pr.State, pr.OldHeads = deliverymodel.PRMerged, []string{shaA}
		old := rec(shaA, state)
		old.Holds = tasktier.HoldsClose
		g, _ := gateOf(&world{record: &deliverymodel.Delivery{PRs: []deliverymodel.PR{pr}}}, old)
		why, err := g.HoldsClose(t.Context(), demoTask())
		require.NoError(t, err)
		assert.Contains(t, why, "a1a1a1a1", state)
	}
}

// A review for the release alone is no review of the merged pull request beside it.
func TestHoldsClose_AReviewForTheReleaseAloneIsNoneOfTheWork(t *testing.T) {
	pr := openPR(1, shaA)
	pr.State = deliverymodel.PRMerged
	fix := rec(shaB, StateOK)
	fix.Pushed, fix.ForRelease, fix.Holds = true, true, tasktier.HoldsNone
	g, _ := gateOf(&world{every: true, record: &deliverymodel.Delivery{PRs: []deliverymodel.PR{pr}}}, fix)
	why, err := g.HoldsClose(t.Context(), demoTask())
	require.NoError(t, err)
	assert.Contains(t, why, "has none yet")
}

// Only a squash that names the task, a title, or a push that nothing ties to its branch: no
// review of the task could answer for such a commit, so the close waits for none.
func TestHoldsClose_NoWorkOfTheTask(t *testing.T) {
	title := openPR(2, shaB)
	title.Branch = ""
	for name, tc := range map[string]struct {
		rec   deliverymodel.Delivery
		noted []string
		holds bool
	}{
		"a squash on main":     {rec: deliverymodel.Delivery{Commits: []deliverymodel.Commit{{Repo: "acme/shop", SHA: shaB, OnDefault: true}}}},
		"a push":               {rec: deliverymodel.Delivery{Commits: []deliverymodel.Commit{{Repo: "acme/shop", SHA: shaB}}}},
		"a title":              {rec: deliverymodel.Delivery{PRs: []deliverymodel.PR{title}}},
		"a report names it":    {rec: deliverymodel.Delivery{Commits: []deliverymodel.Commit{{Repo: "acme/shop", SHA: shaB, OnDefault: true}}}, noted: []string{shaB}, holds: true},
		"its own pull request": {rec: deliverymodel.Delivery{PRs: []deliverymodel.PR{openPR(1, shaA)}}, holds: true},
	} {
		g, _ := gateOf(&world{every: true, record: &tc.rec, noted: tc.noted, repos: []string{"acme/shop"}})
		why, err := g.HoldsClose(t.Context(), demoTask())
		require.NoError(t, err)
		assert.Equal(t, tc.holds, why != "", "%s: %s", name, why)
	}
}
