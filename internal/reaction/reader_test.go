package reaction

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// planBy plans the last hand-over of w; codex says whether Codex can read the work.
func planBy(t *testing.T, w *world, codex bool) []*Record {
	t.Helper()
	return planTask(t, w, demoTask(), codex)
}

func planTask(t *testing.T, w *world, task *taskmodel.Task, codex bool) []*Record {
	t.Helper()
	p := w.planner()
	p.Codex = func(_ context.Context, _ *taskmodel.Task, person string) (bool, error) {
		assert.Equal(t, "alice", person)
		return codex, nil
	}
	got, err := p.Plan(t.Context(), task, "alice", nil, true)
	require.NoError(t, err)
	return got
}

func onMain() *world {
	return &world{every: true, repos: []string{"acme/shop"}, commits: map[string][]Commit{"acme/shop": {{SHA: shaA, At: noon}}}, report: handOver(taskmodel.CommitRef{SHA: shaA})}
}

func onPullRequest() *world {
	w := onMain()
	w.report, w.record = handOver(), &deliverymodel.Delivery{PRs: []deliverymodel.PR{openPR(7, shaA)}}
	return w
}

// The setting starts one review of the hand-over: by Codex when Claude did the work,
// by a Claude run when Codex did it or no machine hosts Codex.
func TestTheSettingStartsOneReviewOfTheRightModel(t *testing.T) {
	for place, make := range map[string]func() *world{"main": onMain, "pull request": onPullRequest} {
		for codex, kind := range map[bool]string{true: tasktier.ReviewCodex, false: tasktier.ReviewCheck} {
			t.Run(place+" "+kind, func(t *testing.T) {
				w, task := make(), demoTask()
				got := planTask(t, w, task, codex)
				require.Len(t, got, 1)
				assert.Equal(t, kind, got[0].Review)
				assert.Equal(t, codex, got[0].AnyModel)
				assert.True(t, got[0].HoldsMerge() && got[0].HoldsClose())

				planTask(t, w, task, !codex) // handed over again; the machine came or went
				require.Len(t, w.stored, 1, "a commit keeps the review it has")
			})
		}
	}
}

func TestACheckAndTheCodexReviewOfATierAreOneReview(t *testing.T) {
	tier := func(holds string) []tasktier.Reaction {
		return []tasktier.Reaction{{Review: tasktier.ReviewCodex, Holds: holds}}
	}
	w := onMain()
	w.gates, w.reactions = true, tier(tasktier.HoldsMerge)
	got := planBy(t, w, true)
	require.Len(t, got, 1)
	assert.Equal(t, tasktier.HoldsBoth, got[0].Holds)
	assert.False(t, got[0].AnyModel, "the tier wants the ok of Codex")

	advice := onMain()
	advice.reactions = tier(tasktier.HoldsMerge) // the gates are off
	got = planBy(t, advice, true)
	require.Len(t, got, 1)
	assert.True(t, got[0].AnyModel)

	own := onMain()
	own.gates, own.reactions = true, tier(tasktier.HoldsMerge)
	assert.Len(t, planBy(t, own, false), 2, "Codex did the work: a Claude run checks it")
}

// A codex review that stands for the check is the review that the setting wants.
func TestGate_ACodexReviewIsTheCheck(t *testing.T) {
	for state, holds := range map[string]bool{StateOK: false, StateRequested: true, StateBack: true, StateExpired: true} {
		r := rec(shaA, state)
		r.Review, r.AnyModel = tasktier.ReviewCodex, true
		w := onPullRequest()
		g, asked := gateOf(w, r)
		why, err := g.HoldsClose(t.Context(), demoTask())
		require.NoError(t, err)
		assert.Equal(t, holds, why != "", state+": "+why)
		h, err := g.MergeHold(t.Context(), demoTask(), "acme/shop", shaA, nil)
		require.NoError(t, err)
		assert.Equal(t, holds, h.Why != "", state)
		assert.Empty(t, *asked, "no second review is asked for")

		h, err = g.MergeHold(t.Context(), demoTask(), "acme/shop", shaA, &Accepted{At: noon.Add(time.Hour)}) // of a Claude session
		require.NoError(t, err)
		assert.Equal(t, state == StateRequested, h.Why != "", state)
	}
}

func TestVerdictOfARunKeepsItsFindings(t *testing.T) {
	long := make([]rune, 400)
	for i := range long {
		long[i] = 'я'
	}
	point := []taskmodel.ReviewPoint{{Severity: taskmodel.SeverityShould, What: "no test", Likelihood: taskmodel.LikelyNow}}
	assert.Len(t, []rune(summaryOf(&taskmodel.Review{Summary: string(long)})), taskmodel.MaxReviewSummary)
	assert.Equal(t, "no test", summaryOf(&taskmodel.Review{Points: point}))
	assert.Equal(t, "fine", summaryOf(&taskmodel.Review{Summary: " fine ", Points: point}))
}
