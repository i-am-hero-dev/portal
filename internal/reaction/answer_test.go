package reaction

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// handOverAt hands the commits over at a time and plans that. It returns what the log
// says of a plan that asked for nothing.
func (w *pushedWorld) handOverAt(at time.Time, shas ...string) []string {
	refs := make([]taskmodel.CommitRef, len(shas))
	for i, sha := range shas {
		refs[i].SHA = sha
	}
	w.report, w.task.Status = handOver(refs...), taskmodel.StatusReview
	w.report.CreatedAt = at
	core, lines := observer.New(zap.InfoLevel)
	w.log = zap.New(core)
	require.NoError(w.t, w.plan(w.t.Context(), PlanInput{TenantID: "alice", Person: "alice"}))
	var why []string
	for _, l := range lines.All() {
		why = append(why, l.ContextMap()["why"].(string))
	}
	return why
}

// No setting and no tier asks for a review. The work that answers a back gets one at the
// hand-over, and the look at what was pushed finds it done.
func TestAnAnswerToABackIsReviewedAtOnce(t *testing.T) {
	for name, set := range map[string]func(w *pushedWorld) Push{
		"on main": func(w *pushedWorld) Push {
			w.onMain(shaB, "fix: rounding (DEMO-1)")
			return mainPush(shaB)
		},
		"in the pull request": func(w *pushedWorld) Push {
			w.openPR(shaB)
			return headPush()
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPushedWorld(t)
			w.every = false
			push := set(w)
			assert.Empty(t, w.handOverAt(noon.Add(2*time.Hour), shaA, shaB))
			assert.Equal(t, started(shaB), w.launched)
			require.Len(t, w.stored, 1)
			assert.True(t, w.stored[0].HoldsMerge())
			assert.Equal(t, Over, w.look(push).Outcome)
			assert.Len(t, w.stored, 1)
			assert.Equal(t, 1, w.plans, "the look asks for nothing more")
		})
	}
}

// The last report that names a commit is of what was sent back: this hand-over named none.
func TestAHandOverThatNamesNoCommitAnswersABack(t *testing.T) {
	for name, set := range map[string]func(w *pushedWorld){
		"moved to review": func(w *pushedWorld) {
			w.task.StatusHistory = []taskmodel.StatusChange{{To: taskmodel.StatusReview, ChangedAt: noon.Add(time.Hour)}}
		},
		"an advisory back left it in review": func(w *pushedWorld) {
			w.later = []*taskmodel.Comment{{CreatedAt: noon.Add(time.Hour), Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPushedWorld(t)
			w.every = false
			w.openPR(shaB)
			set(w)
			w.handOverAt(noon.Add(-time.Hour), shaA)
			assert.Equal(t, started(shaB), w.launched)
		})
	}
}

// Both pull requests were sent back, and only one of them is fixed.
func TestTheOtherPullRequestStaysHeld(t *testing.T) {
	for name, set := range map[string]func(w *pushedWorld){
		"nothing asks":     func(w *pushedWorld) { w.every = false },
		"the project asks": func(*pushedWorld) {},
		"the tier asks": func(w *pushedWorld) {
			w.every, w.gates = false, true
			w.reactions = []tasktier.Reaction{{Review: tasktier.ReviewCheck, Holds: tasktier.HoldsBoth}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPushedWorld(t)
			set(w)
			w.openPR(shaA)
			w.record.PRs = append(w.record.PRs, openPR(8, shaC))
			w.github[8] = w.record.PRs[1].Live()
			w.stored = []*Record{{TaskID: w.task.ID, Repo: "acme/shop", SHA: shaA, Commits: []string{shaA}, Review: tasktier.ReviewCodex, AnyModel: true, Holds: tasktier.HoldsBoth, State: StateBack}}
			assert.Empty(t, w.handOverAt(noon.Add(3*time.Hour), shaC), "it started a review")
			assert.Equal(t, started(shaC), w.launched)
			assert.False(t, w.stored[0].Stale)
			w.stored[1].State = StateOK
			why, err := (&Gate{Records: w.world, Plan: w.planner()}).HoldsClose(t.Context(), w.task)
			require.NoError(t, err)
			assert.Contains(t, why, "said back")

			// A newer commit that was made on both ends: a push to the other pull request, which
			// GitHub's events have not told yet.
			const next = "d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4"
			w.commits["acme/shop"] = append(w.commits["acme/shop"], Commit{SHA: next, At: noon.Add(24 * time.Hour)})
			w.github[8] = deliverymodel.Live{SHA: next, State: deliverymodel.PROpen}
			w.handOverAt(noon.Add(4*time.Hour), next)
			for _, r := range w.stored[1:] {
				r.State = StateOK
			}
			assert.Contains(t, w.launched, started(next)[0])
			assert.False(t, w.stored[0].Stale)
			why, err = (&Gate{Records: w.world, Plan: w.planner()}).HoldsClose(t.Context(), w.task)
			require.NoError(t, err)
			assert.Contains(t, why, "said back")

			if name == "nothing asks" {
				return // what was sent back is asked of nobody then, so it holds without a look
			}
			const last = "e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5"
			w.commits["acme/shop"] = append(w.commits["acme/shop"], Commit{SHA: last, At: noon.Add(48 * time.Hour)})
			w.down = errors.New("GitHub is away")
			w.report = handOver(taskmodel.CommitRef{SHA: last})
			w.report.CreatedAt = noon.Add(5 * time.Hour)
			require.ErrorContains(t, w.plan(t.Context(), PlanInput{TenantID: "alice", Person: "alice"}), "GitHub is away")
			assert.False(t, w.stored[0].Stale)
			assert.Contains(t, w.launched, started(last)[0], "the new commit does not wait for that")
			w.down = delivery.ErrNoAccess
			w.handOverAt(noon.Add(5*time.Hour), last)
			assert.False(t, w.stored[0].Stale, "nothing says that it moved")

			w.down, w.github[7] = nil, deliverymodel.Live{SHA: last, State: deliverymodel.PROpen}
			w.handOverAt(noon.Add(6*time.Hour), last)
			assert.True(t, w.stored[0].Stale, "its own pull request moved")
		})
	}
}

func TestAPlanThatMakesNothingNewIsLogged(t *testing.T) {
	w := newPushedWorld(t) // the project asks
	w.openPR(shaB)
	at := noon.Add(2 * time.Hour)
	assert.Empty(t, w.handOverAt(at, shaB))
	assert.Equal(t, []string{"the codex review of " + shaB[:8] + " is not done yet"}, w.handOverAt(at, shaB))
	w.stored[0].State = StateOK
	assert.Equal(t, []string{"the codex review of " + shaB[:8] + " said ok"}, w.handOverAt(at, shaB))

	// Another plan stores the record after this one has read what is there.
	w.stored = nil
	w.beforeStore = func() {
		w.beforeStore = nil
		w.stored = []*Record{{TaskID: w.task.ID, Repo: "acme/shop", SHA: shaB, Review: tasktier.ReviewCodex, State: StateRequested}}
	}
	assert.Equal(t, []string{"the codex review of " + shaB[:8] + " is not done yet"}, w.handOverAt(at, shaB))
}

func TestTheLookCameBeforeTheHandOver(t *testing.T) {
	w := newPushedWorld(t)
	w.every = false
	w.openPR(shaB)
	assert.Equal(t, Over, w.look(headPush()).Outcome)
	w.handOverAt(noon.Add(2*time.Hour), shaB)
	assert.Len(t, w.stored, 1, "one review of the commit")
	assert.False(t, w.stored[0].Stale)
}

func TestWhatAnswersNoBackAsksForNothing(t *testing.T) {
	const nobody = "\"review every hand-over\" is off for the project, the tier of the task asks for none, and the last verdict is no back that this answers"
	for name, tc := range map[string]struct {
		set func(w *pushedWorld)
		at  time.Time
		sha string
		why string
	}{
		"the first hand-over":           {func(w *pushedWorld) { w.said = nil }, noon.Add(time.Hour), shaB, nobody},
		"a report from before the back": {func(*pushedWorld) {}, noon.Add(-time.Minute), shaB, nobody},
		"a report of the same moment":   {func(*pushedWorld) {}, noon, shaB, nobody},
		"an ok came after the back":     {func(w *pushedWorld) { w.verdict(taskmodel.ReviewOK, shaA, noon.Add(time.Minute)) }, noon.Add(time.Hour), shaB, nobody},
		"moved to review before the back": {func(w *pushedWorld) {
			w.task.StatusHistory = []taskmodel.StatusChange{{To: taskmodel.StatusReview, ChangedAt: noon.Add(-time.Minute)}}
		}, noon.Add(-time.Hour), shaB, nobody},
		"iamhero undid the move of the back": {func(w *pushedWorld) {
			w.task.StatusHistory = []taskmodel.StatusChange{{To: taskmodel.StatusReview, ChangedAt: noon.Add(time.Minute), Auto: true}}
		}, noon.Add(-time.Hour), shaB, nobody},
		"the only back came too late":        {func(w *pushedWorld) { w.said[0].Review.Late = true }, noon.Add(time.Hour), shaB, nobody},
		"the commit that was sent back":      {func(*pushedWorld) {}, noon.Add(time.Hour), shaA, "commit " + shaA[:8] + " has a verdict already"},
		"no commit and no open pull request": {func(*pushedWorld) {}, noon.Add(time.Hour), "", "it names no commit, and the task has no open pull request in a repo of the project"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPushedWorld(t)
			w.every = false
			tc.set(w)
			var shas []string
			if tc.sha != "" {
				shas = append(shas, tc.sha)
			}
			assert.Equal(t, []string{tc.why}, w.handOverAt(tc.at, shas...))
			assert.Empty(t, w.stored)
		})
	}
}
