package reaction

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// secondPR opens a second pull request of the task beside the one of openPR.
func (w *pushedWorld) secondPR(head string, number int, branch string) {
	w.record.PRs = append(w.record.PRs, deliverymodel.PR{Repo: "acme/shop", Number: number, Branch: branch, State: deliverymodel.PROpen, HeadSHA: head})
	w.github[number] = w.record.PRs[len(w.record.PRs)-1].Live()
}

// GitHub says what is newer. The clock of another machine, or a rebase, does not.
func TestAFixWithAnOlderTimeIsReviewed(t *testing.T) {
	w := newPushedWorld(t)
	w.commits["acme/shop"][1].At = noon.Add(-10 * time.Hour)
	w.onMain(shaB, "fix: rounding (DEMO-1)")
	w.noted = []string{shaB}
	w.look(mainPush(shaB))
	assert.Equal(t, started(shaB), w.launched)

	w.handOver(shaA) // an answer to a scenario names the old commit
	require.Len(t, w.stored, 1)
	assert.False(t, w.stored[0].Stale)
	w.handOver(shaC)
	require.Len(t, w.stored, 2)
	assert.True(t, w.stored[0].Stale)
	assert.Contains(t, w.stored[1].Commits, shaB, "nobody had read it yet")
}

// An open pull request does not have what is on the default branch, so its review
// says nothing about a fix there.
func TestAFixOnMainBesideAnOpenPullRequest(t *testing.T) {
	w := newPushedWorld(t)
	w.openPR(shaC)
	w.apart = []string{shaC}
	w.stored = []*Record{{TaskID: w.task.ID, Repo: "acme/shop", SHA: shaC, Review: tasktier.ReviewCodex, AnyModel: true, State: StateOK, Holds: tasktier.HoldsBoth, CreatedAt: noon.Add(time.Minute)}}
	w.onMain(shaB, "fix: rounding (DEMO-1)")
	w.look(mainPush(shaB))
	assert.Equal(t, started(shaB), w.launched)
	require.Len(t, w.stored, 2)
	assert.False(t, w.stored[0].Stale, "the pull request keeps its ok")

	w.handOver(shaA)
	assert.False(t, w.stored[0].Stale)
	assert.False(t, w.stored[1].Stale, "a hand-over keeps both")
}

// The pull request goes into a release branch. A fix for main was made on its end.
func TestAFixOnMainLeavesTheBackOfAnOpenPullRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		set        func(w *pushedWorld)
		holds      bool
		fails      bool
		unreported bool
	}{
		"it is open as it was":                {holds: true, set: func(*pushedWorld) {}},
		"GitHub cannot be read":               {holds: true, fails: true, set: func(w *pushedWorld) { w.down = errors.New("GitHub is away") }},
		"merged, and no report names the fix": {holds: true, unreported: true, set: func(w *pushedWorld) { w.github[7] = deliverymodel.Live{SHA: shaA, State: deliverymodel.PRMerged} }},
		"it was merged meanwhile":             {set: func(w *pushedWorld) { w.github[7] = deliverymodel.Live{SHA: shaA, State: deliverymodel.PRMerged} }},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPushedWorld(t)
			w.record.Commits = nil
			w.openPR(shaA)
			w.stored = []*Record{{TaskID: w.task.ID, Repo: "acme/shop", SHA: shaA, Commits: []string{shaA}, Review: tasktier.ReviewCodex, AnyModel: true, Holds: tasktier.HoldsBoth, State: StateBack}}
			tc.set(w)
			if !tc.unreported {
				w.report = handOver(taskmodel.CommitRef{SHA: shaB})
			}
			p := w.planner()
			p.GitHub = w
			open, err := p.PlanFixes(t.Context(), w.task, "alice", []Fix{{Repo: "acme/shop", SHA: shaB, Commits: []string{shaB}}})
			assert.Equal(t, tc.fails, err != nil)
			require.Len(t, open, 1)
			assert.Equal(t, shaB, open[0].SHA)
			assert.Equal(t, !tc.unreported, open[0].HoldsClose() && open[0].HoldsMerge(), "the release alone reads it")
			for _, r := range w.stored[1:] {
				r.State = StateOK
			}
			why, err := (&Gate{Records: w.world, Plan: w.planner()}).HoldsClose(t.Context(), w.task)
			require.NoError(t, err)
			if tc.holds {
				assert.Contains(t, why, "said back")
			} else {
				assert.Empty(t, why)
			}
		})
	}
}

// Only the pull request that is ready gets its review: not the unfinished one, and
// not one that somebody else made.
func TestOnePushOfTwoPullRequests(t *testing.T) {
	for name, other := range map[string]func(w *pushedWorld){
		"unfinished": func(w *pushedWorld) {
			w.secondPR(shaC, 8, "hero/DEMO-1")
			w.record.Commits = append(w.record.Commits, deliverymodel.Commit{Repo: "acme/shop", SHA: shaC, Title: "[wip] more (DEMO-1)"})
		},
		"of somebody else": func(w *pushedWorld) { w.secondPR(shaC, 9, "patch-1") },
	} {
		t.Run(name, func(t *testing.T) {
			w := newPushedWorld(t)
			w.openPR(shaB)
			other(w)
			w.look(headPush())
			assert.Equal(t, started(shaB), w.launched)

			main := newPushedWorld(t)
			other(main)
			main.onMain(shaB, "fix: rounding (DEMO-1)")
			main.look(mainPush(shaB))
			assert.Equal(t, started(shaB), main.launched, "a push to main asks for nothing else")
		})
	}
}

// What changes between the look and the plan gets no review: the new commit has its
// own wait.
func TestAFixThatIsGoneWhenItsReviewStarts(t *testing.T) {
	pr := newPushedWorld(t)
	pr.openPR(shaB)
	pr.between = func() { pr.openPR(shaC) }
	pr.look(headPush())
	assert.Empty(t, pr.launched)
	assert.Equal(t, 1, pr.read, "the record is read anew, which tells of the new commit")

	closed := newPushedWorld(t)
	closed.openPR(shaB)
	closed.between = func() { closed.github[7] = deliverymodel.Live{SHA: shaB, State: deliverymodel.PRClosed} }
	closed.look(headPush())
	assert.Empty(t, closed.launched)

	main := newPushedWorld(t)
	main.onMain(shaB, "fix: rounding (DEMO-1)")
	main.between = func() { main.gone = []string{shaB} }
	main.look(mainPush(shaB))
	assert.Empty(t, main.launched)
	assert.Empty(t, main.stored)
}

// A pull request that was ready before the back answers nothing when another one of
// the task gets the fix.
func TestOnlyThePushedPullRequestIsReviewed(t *testing.T) {
	w := newPushedWorld(t)
	w.openPR(shaB)
	w.secondPR(shaC, 8, "hero/DEMO-1")
	w.repos = append(w.repos, "acme/web")
	w.record.PRs[1].Repo, w.commits["acme/web"] = "acme/web", []Commit{{SHA: shaC, At: noon}}
	w.look(headPush())
	assert.Equal(t, started(shaB), w.launched)
	w.look(Push{Repo: "acme/web", PR: 8, At: noon.Add(time.Hour)})
	assert.Equal(t, started(shaB, shaC), w.launched)
}

// A review can wait a day for its place or for money. Then the commit has to be there
// still, and nothing newer of the task may have landed on it.
func TestTheTargetIsLookedAtAgainAfterAWait(t *testing.T) {
	const other = "d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4"
	for name, tc := range map[string]struct {
		pr     bool
		change func(w *pushedWorld)
		there  bool
		waits  []string
	}{
		"nothing changed": {there: true},
		"a commit of another task landed": {there: true, change: func(w *pushedWorld) {
			w.commits["acme/shop"] = append(w.commits["acme/shop"], Commit{SHA: other})
			w.onMain(other, "fix: a thing (DEMO-2)")
		}},
		"unfinished work of the task landed": {there: true, change: func(w *pushedWorld) { w.onMain(shaC, "[wip] more (DEMO-1)") }},
		"newer work of the task landed":      {change: func(w *pushedWorld) { w.onMain(shaC, "fix: more (DEMO-1)") }, waits: []string{shaC}},
		"main was rewritten":                 {change: func(w *pushedWorld) { w.gone = []string{shaB} }},
		"the pull request as it was":         {pr: true, there: true},
		"the pull request has a new commit":  {pr: true, change: func(w *pushedWorld) { w.openPR(shaC) }},
		"the pull request was closed": {pr: true, change: func(w *pushedWorld) {
			w.github[7] = deliverymodel.Live{SHA: shaB, State: deliverymodel.PRClosed}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			w, push := newPushedWorld(t), mainPush(shaB)
			if tc.pr {
				w.openPR(shaB)
				push = headPush()
			} else {
				w.onMain(shaB, "fix: rounding (DEMO-1)")
			}
			w.look(push)
			require.Len(t, w.stored, 1)
			if tc.change != nil {
				tc.change(w)
			}
			there, err := w.pushed().There(t.Context(), w.task, w.stored[0])
			require.NoError(t, err)
			assert.Equal(t, tc.there, there)
			assert.Equal(t, tc.waits, w.waits, "newer work gets the whole wait for its hand-over")
		})
	}
	w := newPushedWorld(t)
	there, err := w.pushed().There(t.Context(), w.task, &Record{Repo: "acme/shop", SHA: "handed-over"})
	require.NoError(t, err)
	assert.True(t, there, "a hand-over names its commit")
}

// Newer work that lands while the fix is planned takes its place.
func TestNewerWorkDuringThePlan(t *testing.T) {
	w := newPushedWorld(t)
	w.onMain(shaB, "fix: rounding (DEMO-1)")
	w.between = func() { w.onMain(shaC, "fix: more (DEMO-1)") }
	w.look(mainPush(shaB))
	assert.Empty(t, w.launched)
	assert.Equal(t, []string{shaC}, w.waits)
}

func TestAForcePushLeavesTheFixBeforeIt(t *testing.T) {
	w := newPushedWorld(t)
	w.onMain(shaB, "fix: rounding (DEMO-1)")
	w.onMain(shaC, "fix: more (DEMO-1)")
	w.gone = []string{shaC}
	w.look(mainPush(shaB), mainPush(shaC))
	assert.Equal(t, started(shaB), w.launched)
	require.Len(t, w.stored, 1)
	assert.Equal(t, []string{shaB}, w.stored[0].Commits)
}

// A hand-over that arrives while the plan of the fix waits answers for it.
func TestAHandOverAndAFixInOnePlan(t *testing.T) {
	fix := Fix{Repo: "acme/shop", SHA: shaB, Commits: []string{shaB}}
	for name, tc := range map[string]struct {
		reported string
		want     []string
	}{
		"the same commit": {shaB, started(shaB, shaB)}, // one record: its workflow has one id
		"a newer commit":  {shaC, started(shaC)},
	} {
		w := newPushedWorld(t)
		w.onMain(shaB, "fix: rounding (DEMO-1)")
		w.report = handOver(taskmodel.CommitRef{SHA: tc.reported})
		require.NoError(t, w.plan(t.Context(), PlanInput{TenantID: "alice", Person: "alice", Fixes: []Fix{fix}}))
		assert.Equal(t, tc.want, w.launched, name)
		assert.Len(t, w.stored, 1, name)
	}
}
