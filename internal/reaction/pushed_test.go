package reaction

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

var shaC = strings.Repeat("c3", 20)

// started is one hosted Codex review of each commit.
func started(shas ...string) []string {
	out := make([]string, len(shas))
	for i, sha := range shas {
		out[i] = tasktier.ReviewCodex + " " + sha
	}
	return out
}

func TestAPushedFixIsReviewedWithoutAHandOver(t *testing.T) {
	for name, push := range map[string]func(w *pushedWorld) Push{
		"on main": func(w *pushedWorld) Push {
			w.onMain(shaB, "fix: rounding (DEMO-1)")
			return mainPush(shaB)
		},
		"to the pull request": func(w *pushedWorld) Push {
			w.openPR(shaB)
			return headPush()
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPushedWorld(t)
			x := push(w)
			took := w.play(x, map[time.Duration]func(*testsuite.TestWorkflowEnvironment){
				2 * time.Minute: func(*testsuite.TestWorkflowEnvironment) { assert.Empty(t, w.launched, "a hand-over may still come") },
			})
			assert.Equal(t, started(shaB), w.launched)
			assert.InDelta(t, Grace.Minutes(), took.Minutes(), 1)
			require.Len(t, w.stored, 1)
			assert.Equal(t, "bob", w.stored[0].OwnerID, "whose machines ran the task")
			assert.Equal(t, name != "on main", w.stored[0].HoldsMerge(), "one on main that no report names is read for the release alone")
			w.play(x, nil)
			assert.Len(t, w.stored, 1, "once per commit")
			assert.Equal(t, 1, w.plans)
		})
	}
}

func TestAHandOverWithinTheGraceStartsTheOnlyReview(t *testing.T) {
	for name, push := range map[string]func(w *pushedWorld) Push{
		"on main": func(w *pushedWorld) Push {
			w.onMain(shaB, "fix: rounding (DEMO-1)")
			return mainPush(shaB)
		},
		"to the pull request": func(w *pushedWorld) Push {
			w.openPR(shaB)
			return headPush()
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPushedWorld(t)
			w.play(push(w), map[time.Duration]func(*testsuite.TestWorkflowEnvironment){time.Minute: func(*testsuite.TestWorkflowEnvironment) { w.handOver(shaB) }})
			assert.Equal(t, started(shaB), w.launched)
			assert.Len(t, w.stored, 1)
			assert.Equal(t, 1, w.plans, "only the hand-over asked")
		})
	}
}

func TestEachPushStartsTheWaitAnew(t *testing.T) {
	w := newPushedWorld(t)
	w.onMain(shaB, "fix: rounding (DEMO-1)")
	took := w.play(mainPush(shaB), map[time.Duration]func(*testsuite.TestWorkflowEnvironment){2 * time.Minute: func(env *testsuite.TestWorkflowEnvironment) {
		w.onMain(shaC, "fix: rounding again (DEMO-1)")
		w.push(env, mainPush(shaC))
	}})
	assert.InDelta(t, 5, took.Minutes(), 1)
	require.Len(t, w.stored, 1)
	assert.Equal(t, shaC, w.stored[0].SHA)
	assert.Contains(t, w.stored[0].Commits, shaB, "one review reads the whole fix")
}

func TestAPushWaitsForTheReviewThatGoesOn(t *testing.T) {
	w := newPushedWorld(t)
	w.onMain(shaB, "fix: rounding (DEMO-1)")
	w.task.ReviewHold = &taskmodel.ReviewHold{ExpiresAt: utc.Now().Add(1000 * time.Hour)}
	w.play(mainPush(shaB), map[time.Duration]func(*testsuite.TestWorkflowEnvironment){40 * time.Minute: func(*testsuite.TestWorkflowEnvironment) {
		assert.Empty(t, w.launched)
		w.task.ReviewHold = nil
	}})
	assert.Equal(t, started(shaB), w.launched)

	mine := newPushedWorld(t)
	mine.onMain(shaB, "fix: rounding (DEMO-1)")
	mine.task.ReviewHold = w.task.ReviewHold
	mine.verdict(taskmodel.ReviewOK, shaB, noon.Add(3*time.Hour))
	assert.Equal(t, Over, mine.look(mainPush(shaB)).Outcome)
	assert.Empty(t, mine.launched, "that review was of this commit")
}

func TestAPushThatCannotBeReadIsSaidOnce(t *testing.T) {
	w := newPushedWorld(t)
	w.openPR(shaB)
	w.down = errors.New("no access")
	took := w.play(headPush(), nil)
	assert.InDelta(t, 24, took.Hours(), 1)
	require.Len(t, w.comments, 1)
	assert.Contains(t, w.comments[0], "Hand the task over")
	assert.Empty(t, w.launched)
}

func TestWhichPushedWorkGetsAReview(t *testing.T) {
	fix := func(w *pushedWorld) { w.onMain(shaB, "fix: rounding (DEMO-1)") }
	for name, tc := range map[string]struct {
		set  func(w *pushedWorld)
		push Push
		want []string
	}{
		"pushed before the back": {fix, Push{Repo: "acme/shop", SHAs: []string{shaB}, At: noon.Add(-time.Minute)}, nil},
		"the last verdict is an ok": {func(w *pushedWorld) {
			fix(w)
			w.verdict(taskmodel.ReviewOK, shaA, noon.Add(time.Minute))
		}, mainPush(shaB), nil},
		"a late ok decides nothing": {func(w *pushedWorld) {
			fix(w)
			w.verdict(taskmodel.ReviewOK, shaA, noon.Add(time.Minute)).Late = true
		}, mainPush(shaB), started(shaB)},
		"never reviewed": {func(w *pushedWorld) { fix(w); w.said = nil }, mainPush(shaB), nil},
		"closed":         {func(w *pushedWorld) { fix(w); w.task.Status = taskmodel.StatusDone }, mainPush(shaB), nil},
		"no review is asked for by the project": {func(w *pushedWorld) {
			fix(w)
			w.every = false
		}, mainPush(shaB), started(shaB)},
		"a newer commit was handed over": {func(w *pushedWorld) {
			fix(w)
			w.onMain(shaC, "fix: more (DEMO-1)")
			w.stored = []*Record{{Repo: "acme/shop", SHA: shaC, State: StateRequested, CreatedAt: noon.Add(time.Minute)}}
		}, mainPush(shaB), nil},
		"only mentioned by a commit of another task": {func(w *pushedWorld) { w.onMain(shaB, "fix: a follow-up (DEMO-2)") }, mainPush(shaB), nil},
		"recorded from a branch before the reviewed commit": {func(w *pushedWorld) {
			fix(w)
			slices.Reverse(w.record.Commits)
			w.stored = []*Record{{Repo: "acme/shop", SHA: shaA, State: StateBack, CreatedAt: noon.Add(-time.Hour)}}
		}, mainPush(shaB), started(shaB)},
		"unfinished pull request": {func(w *pushedWorld) {
			w.openPR(shaB)
			w.record.Commits = append(w.record.Commits, deliverymodel.Commit{Repo: "acme/shop", SHA: shaB, Title: "[WIP] rounding (DEMO-1)"})
		}, headPush(), nil},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPushedWorld(t)
			tc.set(w)
			assert.Equal(t, Over, w.look(tc.push).Outcome)
			assert.Equal(t, tc.want, w.launched)
		})
	}
}

func TestThePullRequestIsReadAgainBeforeItsReview(t *testing.T) {
	w := newPushedWorld(t)
	w.openPR(shaB)
	w.github[7] = deliverymodel.Live{SHA: shaC, State: deliverymodel.PROpen}
	assert.Equal(t, Later, w.look(headPush()).Outcome)
	assert.Equal(t, 1, w.read)
	assert.Empty(t, w.launched, "a commit that was replaced is not reviewed")
	w.openPR(shaC) // the read put the record right
	assert.Equal(t, Over, w.look(headPush()).Outcome)
	assert.Equal(t, started(shaC), w.launched)
}

// A later report that names only the old commit, such as an answer to a scenario,
// must not stop the review of the fix.
func TestAReportOfOldCommitsKeepsTheReviewOfThePush(t *testing.T) {
	w := newPushedWorld(t)
	w.onMain(shaB, "fix: rounding (DEMO-1)")
	w.noted = []string{shaB} // in a report of progress
	w.look(mainPush(shaB))
	assert.True(t, w.stored[0].HoldsMerge())
	w.handOver(shaA)
	require.Len(t, w.stored, 1)
	assert.Equal(t, shaB, w.stored[0].SHA)
	assert.False(t, w.stored[0].Stale)

	w.handOver(shaC)
	require.Len(t, w.stored, 2)
	assert.True(t, w.stored[0].Stale, "a newer commit takes its place")
	assert.Contains(t, w.stored[1].Commits, shaB)
}

func TestPlanInputKeepsWhatAnEarlierOneNames(t *testing.T) {
	head := &Head{Repo: "acme/shop", SHA: shaA}
	b, c := Fix{Repo: "acme/shop", SHA: shaB, Commits: []string{shaB}}, Fix{Repo: "acme/shop", SHA: shaC, Commits: []string{shaC}}
	pr := Fix{Repo: "acme/shop", SHA: shaA, PR: 7}
	got := PlanInput{Person: "bob", Fixes: []Fix{c}, OnlyFixes: true}.withEarlier(&PlanInput{Person: "alice", Head: head, Fixes: []Fix{b, pr}})
	assert.Equal(t, PlanInput{Person: "bob", Head: head, Fixes: []Fix{{Repo: "acme/shop", SHA: shaC, Commits: []string{shaB, shaC}}, pr}}, got)
	assert.Equal(t, []string{shaC}, c.Commits)
}
