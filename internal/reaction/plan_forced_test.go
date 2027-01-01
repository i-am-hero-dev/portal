package reaction

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// forced is a task whose branch had shaA until a forced push put shaB there. The report
// names both.
func forced() *world {
	pr := openPR(1, shaB)
	pr.Branch, pr.OldHeads = "hero/DEMO-1", []string{shaA}
	return &world{
		every: true, repos: []string{"acme/shop"}, apart: []string{shaA},
		// The old commit has the newer time.
		commits: map[string][]Commit{"acme/shop": {{SHA: shaA, At: noon.Add(time.Hour)}, {SHA: shaB, At: noon}}},
		report:  handOver(taskmodel.CommitRef{SHA: shaA}, taskmodel.CommitRef{SHA: shaB}),
		record: &deliverymodel.Delivery{
			TaskKey:  "DEMO-1",
			Commits:  []deliverymodel.Commit{{Repo: "Acme/Shop", SHA: shaA}, {Repo: "Acme/Shop", SHA: shaB}},
			Branches: []deliverymodel.Branch{{Repo: "Acme/Shop", Name: "hero/DEMO-1", LastSHA: shaB}},
			PRs:      []deliverymodel.PR{pr},
		},
	}
}

func TestAForcePushedBranchGetsItsReviewAtOnce(t *testing.T) {
	both := handOver(taskmodel.CommitRef{SHA: shaA}, taskmodel.CommitRef{SHA: shaB})
	for name, set := range map[string]func(w *world){
		"both reported, GitHub still has the old one": func(w *world) { w.report = both },
		"both reported, the old one is gone":          func(w *world) { w.report, w.commits["acme/shop"] = both, w.commits["acme/shop"][1:] },
		"only the new one reported":                   func(w *world) { w.report = handOver(taskmodel.CommitRef{SHA: shaB}) },
		"only the old one reported":                   func(w *world) { w.report = handOver(taskmodel.CommitRef{SHA: shaA}) },
		"pushed over before the pull request": func(w *world) {
			w.report, w.record.PRs[0].OldHeads, w.record.Branches[0].Old = both, nil, []string{shaA}
		},
		"the first push that is told is the forced one": func(w *world) {
			w.report, w.record.Branches, w.record.PRs = both, nil, nil
			w.record.PushOwn(&deliverymodel.HeadEvent{Repo: "Acme/Shop", Before: shaA, Head: shaB})
			opened := openPR(1, shaB)
			opened.Branch = "hero/DEMO-1"
			w.record.FollowPR(&opened, &deliverymodel.HeadEvent{Repo: "Acme/Shop", Head: shaB, Opened: true})
			w.commits["acme/shop"] = w.commits["acme/shop"][1:]
		},
		"the branch is told of late": func(w *world) { w.report, w.record.Branches[0].LastSHA = both, shaA },
	} {
		t.Run(name, func(t *testing.T) {
			w := forced()
			p := newPlanned(w)
			w.commits = forced().commits
			set(w)
			p.l.green[shaB] = true
			p.Planner.Codex = func(context.Context, *taskmodel.Task, string) (bool, error) { return true, nil }
			p.handOver(t)
			assert.Equal(t, []string{shaB}, p.launched)
			assert.Equal(t, int64(1), p.l.turns, "the first try is enough")
			assert.Empty(t, p.d.comments)
			require.Len(t, w.stored, 1)
			assert.Equal(t, tasktier.ReviewCodex, w.stored[0].Review)
			assert.Equal(t, []string{shaB}, w.stored[0].Commits, "the review does not speak for the old commit")
		})
	}
}

func TestWhatIsStillPartOfTheHandOver(t *testing.T) {
	const other = "d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4"
	for name, tc := range map[string]struct {
		set  func(w *world)
		want []string // commits of the one review
	}{
		"below the head": {func(w *world) { w.apart = nil }, []string{shaB, shaA}},
		"the branch is told of the new head first": {func(w *world) { // shaA is the new one here
			w.record.PRs[0].OldHeads, w.record.Branches[0].LastSHA = nil, shaA
		}, []string{shaB, shaA}},
		"in a merged pull request": {func(w *world) {
			merged := openPR(2, shaA)
			merged.State = deliverymodel.PRMerged
			w.record.PRs = append(w.record.PRs, merged)
		}, []string{shaB, shaA}},
		"nobody told of it, and it is there": {func(w *world) {
			w.record.Commits, w.record.PRs[0].OldHeads = nil, nil
		}, []string{shaB, shaA}},
		"the end of another branch of the task": {func(w *world) {
			w.record.Branches = append(w.record.Branches, deliverymodel.Branch{Repo: "Acme/Shop", Name: "try/DEMO-1", LastSHA: shaA})
		}, []string{shaB, shaA}},
		"on main": {func(w *world) { w.apart = []string{shaB} }, []string{shaB, shaA}},
		"pushed to a branch of another name": {func(w *world) {
			w.record.PRs[0].OldHeads = []string{other}
		}, []string{shaB, shaA}},
		"the open pull request only names the task": {func(w *world) { w.record.PRs[0].Branch = "fix/rounding" }, []string{shaB, shaA}},
		"no open pull request":                      {func(w *world) { w.record.PRs[0].State = "closed" }, []string{shaB, shaA}},
	} {
		t.Run(name, func(t *testing.T) {
			w := forced()
			tc.set(w)
			_, err := w.planner().Plan(t.Context(), demoTask(), "alice", nil, true)
			require.NoError(t, err)
			require.NotEmpty(t, w.stored)
			var named []string
			for _, r := range w.stored {
				named = append(named, r.Commits...)
				assert.Empty(t, r.Left)
			}
			assert.ElementsMatch(t, tc.want, named)
		})
	}
	t.Run("not pushed yet", func(t *testing.T) {
		w := forced()
		w.report = handOver(taskmodel.CommitRef{SHA: other}, taskmodel.CommitRef{SHA: shaB})
		_, err := w.planner().Plan(t.Context(), demoTask(), "alice", nil, true)
		require.ErrorIs(t, err, ErrNoCommit)
	})
	t.Run("GitHub fails", func(t *testing.T) {
		w := forced()
		p := w.planner()
		p.Commits = away{finder{w}}
		_, err := p.Plan(t.Context(), demoTask(), "alice", nil, false)
		require.ErrorContains(t, err, "GitHub is away")
		assert.Empty(t, w.stored)
	})
}

// away answers no question about a branch.
type away struct{ finder }

func (away) Contains(context.Context, string, string, string, string) (bool, error) {
	return false, errors.New("GitHub is away")
}

func TestClose_ACommitThatWasPushedOver(t *testing.T) {
	w, task := forced(), demoTask()
	_, err := w.planner().Plan(t.Context(), task, "alice", nil, true)
	require.NoError(t, err)
	require.Len(t, w.stored, 1)
	holds := func() string {
		why, herr := (&Gate{Records: w, Plan: w.planner()}).HoldsClose(t.Context(), task)
		require.NoError(t, herr)
		return why
	}
	assert.Contains(t, holds(), "is not done yet")
	w.stored[0].State = StateOK
	assert.Empty(t, holds(), "nobody waits for a review of the old commit")

	w.record.Commits[0].OnDefault = true
	assert.Contains(t, holds(), "commit "+shaA[:8], "it was pushed to main after all")
	w.record.Commits[0].OnDefault = false
	w.record.Branches = append(w.record.Branches, deliverymodel.Branch{Repo: "Acme/Shop", Name: "try/DEMO-1", LastSHA: shaA})
	assert.Contains(t, holds(), "commit "+shaA[:8], "another branch ends with it")
	w.record.Branches = w.record.Branches[:1]

	w.record.PRs[0].State = deliverymodel.PRMerged
	w.record.Branches[0].LastSHA = shaA
	assert.Empty(t, holds(), "merged, and the branch was not told of the last push")
	w.record.Branches[0].Old = []string{shaB}
	assert.Contains(t, holds(), "commit "+shaA[:8], "it was pushed again after the last commit")
	w.record.Branches[0].Old = nil
	w.record.Branches[0].LastSHA = shaB

	w.record.PRs[0].State, w.record.PRs[0].Commits = deliverymodel.PRMerged, []string{shaA, shaC}
	assert.Contains(t, holds(), "commit "+shaA[:8], "it was merged under a later commit")
	w.record.PRs[0].Commits, w.record.PRs[0].HeadSHA = nil, shaC
	w.record.Commits = append(w.record.Commits, deliverymodel.Commit{Repo: "Acme/Shop", SHA: shaC, Prev: shaA})
	assert.Contains(t, holds(), "commit "+shaA[:8], "the same before the commits of the merge are read")
	w.record.PRs[0].State, w.record.PRs[0].HeadSHA = deliverymodel.PROpen, shaB
	assert.Empty(t, holds())

	w.record.PRs[0].HeadSHA = shaA
	assert.Contains(t, holds(), shaA[:8], "the branch went back to it")
}

func TestWorker_APlanThatWaitsSaysSo(t *testing.T) {
	for name, fails := range map[string]func(l *line, with error){
		"the plan of the tests":      func(l *line, with error) { l.fail = with },
		"the note that they are due": func(l *line, with error) { l.noBegin = with },
	} {
		t.Run(name, func(t *testing.T) {
			p := newPlanned(&world{every: true, report: handOver(taskmodel.CommitRef{SHA: shaA})})
			p.l.green[shaA] = true
			fails(p.l, errors.New("GitHub is away"))
			p.asked(t, func(env *testsuite.TestWorkflowEnvironment) {
				env.RegisterDelayedCallback(func() { assert.Empty(t, p.d.comments, "a short wait is not worth a word") }, 2*time.Minute)
				env.RegisterDelayedCallback(func() {
					assert.Len(t, p.d.comments, 1, "however many tries there were since")
					p.d.steps += 2 // out of review and on, by hand
				}, 6*time.Minute)
				env.RegisterDelayedCallback(func() {
					assert.Len(t, p.d.comments, 1, "a move is no hand-over")
					fails(p.l, nil)
				}, 9*time.Minute)
			})
			require.Len(t, p.d.comments, 1, "it was planned in the end")
			assert.Contains(t, p.d.comments[0], "GitHub is away")
			assert.Contains(t, p.launched, shaA)
		})
	}
}

// Each try takes a minute and a half, so few of them are a long wait already.
func TestWorker_ASlowPlanThatWaitsSaysSo(t *testing.T) {
	p := newPlanned(&world{every: true, report: handOver(taskmodel.CommitRef{SHA: shaA})})
	p.l.green[shaA], p.l.noBegin = true, errors.New("GitHub is away")
	tries := 0
	p.sinceAsked = func(ctx context.Context) time.Duration {
		tries = int(activity.GetInfo(ctx).Attempt)
		if tries == 3 {
			p.l.noBegin = nil
		}
		return time.Duration(tries) * 90 * time.Second
	}
	p.handOver(t)
	assert.Equal(t, 3, tries, "the fourth try works")
	require.Len(t, p.d.comments, 1)
	assert.Contains(t, p.launched, shaA)
}

func TestWorker_AnotherMoveToReviewIsAnotherHandOver(t *testing.T) {
	p := newPlanned(&world{every: true, report: handOver(taskmodel.CommitRef{SHA: shaA})})
	in := PlanInput{TenantID: "alice", TaskID: bson.NewObjectID().Hex()}
	for i, to := range []string{taskmodel.StatusReview, taskmodel.StatusInProgress, taskmodel.StatusReview} {
		p.d.to, p.d.steps = append(p.d.to, to), i+1
		require.NoError(t, p.planWaits(t.Context(), in, errors.New("GitHub is away")))
		assert.Len(t, p.d.comments, []int{1, 1, 2}[i])
	}
}

// GitHub merged shaB, and the push after that is told before the merge is.
func TestClose_APushAfterTheMergeIsWork(t *testing.T) {
	rec := &deliverymodel.Delivery{TaskKey: "DEMO-1"}
	push := func(before, head string) {
		rec.PushOwn(&deliverymodel.HeadEvent{Repo: "Acme/Shop", Before: before, Head: head})
	}
	push("", shaB)
	pr := openPR(1, shaB)
	pr.Branch = "hero/DEMO-1"
	rec.FollowPR(&pr, &deliverymodel.HeadEvent{Repo: "Acme/Shop", Head: shaB, Opened: true})
	push(shaB, shaC)
	own := rec.FindPR("Acme/Shop", 1)
	require.NoError(t, rec.Confirm(own, own.ReadAs(deliverymodel.Live{SHA: shaB, State: deliverymodel.PRMerged}, true), noon))
	assert.Contains(t, currentTips(rec, "acme/shop"), shaC)
}
