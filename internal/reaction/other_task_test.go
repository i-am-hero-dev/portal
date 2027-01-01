package reaction

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// besideAnother is the task DEMO-1 with its pull request at shaA. The title of the one of
// DEMO-2 at shaB, which the same session handed over before, names DEMO-1 too.
func besideAnother(refs ...taskmodel.CommitRef) *world {
	own, other := openPR(1, shaA), openPR(2, shaB)
	own.Branch, other.Branch = "hero/DEMO-1", "hero/DEMO-2"
	return &world{
		every: true, repos: []string{"acme/shop"}, report: handOver(refs...),
		commits: map[string][]Commit{"acme/shop": {{SHA: shaA, At: noon}, {SHA: shaB, At: noon}}},
		record:  &deliverymodel.Delivery{TaskKey: "DEMO-1", PRs: []deliverymodel.PR{own, other}},
	}
}

func TestPlan_ThePullRequestOfAnotherTask(t *testing.T) {
	w, task := besideAnother(taskmodel.CommitRef{SHA: shaA}), demoTask()
	old := &Record{TaskID: task.ID, Repo: "acme/shop", SHA: shaB, Review: tasktier.ReviewCheck, State: StateRequested}
	w.stored = []*Record{old} // asked for before iamhero told the two apart
	got, err := w.planner().Plan(t.Context(), task, "alice", nil, true)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, shaA, got[0].SHA)
	assert.True(t, old.Stale)

	w = besideAnother(taskmodel.CommitRef{SHA: shaA})
	got, err = w.planner().Plan(t.Context(), demoTask(), "alice", &Head{Repo: "acme/shop", SHA: shaB}, true)
	require.NoError(t, err)
	require.Len(t, got, 1, "also when the head is asked for")
	assert.Equal(t, shaA, got[0].SHA)

	w = besideAnother(taskmodel.CommitRef{SHA: shaA})
	w.record.PRs = w.record.PRs[:1]
	got, err = w.planner().Plan(t.Context(), demoTask(), "alice", &Head{Repo: "acme/shop", SHA: shaB}, true)
	require.NoError(t, err)
	require.Len(t, got, 1, "also when the record does not know the head at all")

	w = besideAnother(taskmodel.CommitRef{SHA: shaA})
	w.record.PRs[1].Branch = "fix-prices"
	got, err = w.planner().Plan(t.Context(), demoTask(), "alice", nil, true)
	require.NoError(t, err)
	require.Len(t, got, 1, "a person's branch that only the title ties")

	w = besideAnother(taskmodel.CommitRef{SHA: shaA}, taskmodel.CommitRef{SHA: shaB})
	got, err = w.planner().Plan(t.Context(), demoTask(), "alice", nil, true)
	require.NoError(t, err)
	assert.Len(t, got, 2, "the report says that both are its work")
}

// The commit is asked for again before the verdict that was set aside is on the task: that
// review is ended first, however long it takes, and the next try starts the new one.
func TestPlan_AnUnfinishedReviewIsEndedFirst(t *testing.T) {
	w, task := besideAnother(taskmodel.CommitRef{SHA: shaA}), demoTask()
	ended := noon.AddDate(0, -1, 0)
	old := &Record{ID: bson.NewObjectID(), TaskID: task.ID, Repo: "acme/shop", SHA: shaA, Review: tasktier.ReviewCheck, State: StateBack, EndedAt: &ended, Verdict: &taskmodel.Review{Verdict: taskmodel.ReviewBack}}
	old.Verdict.SetAside()
	w.stored = []*Record{old}
	for range 2 {
		got, err := w.planner().Plan(t.Context(), task, "alice", nil, true)
		require.ErrorIs(t, err, errFinishing, "it is tried again")
		require.Len(t, got, 1)
		assert.Same(t, old, got[0], "its workflow runs again")
		assert.Equal(t, []*Record{old}, w.stored)
	}
	old.Finished = true
	got, err := w.planner().Plan(t.Context(), task, "alice", nil, true)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, StateRequested, got[0].State)
}

func TestHoldsClose_ThePullRequestOfAnotherTask(t *testing.T) {
	onlyOther := besideAnother()
	onlyOther.record.PRs = onlyOther.record.PRs[1:]
	known := besideAnother()
	known.report, known.record = nil, nil
	known.others = []deliverymodel.Delivery{{TaskID: bson.NewObjectID(), TaskKey: "DEMO-2", Branches: []deliverymodel.Branch{{Name: "hero/DEMO-2", LastSHA: shaB}}}}
	old := rec(shaB, StateBack) // from before a back at it was set aside
	old.Holds = tasktier.HoldsBoth
	for name, tc := range map[string]struct {
		w       *world
		records []Record
	}{
		"a report names the work":                {w: besideAnother(taskmodel.CommitRef{SHA: shaA})},
		"none does":                              {w: besideAnother()},
		"the other pull request is the only one": {w: onlyOther},
		"only the other task knows the commit":   {w: known, records: []Record{old}},
		"an old record has a back at it":         {w: besideAnother(taskmodel.CommitRef{SHA: shaA}), records: []Record{old}},
	} {
		w := tc.w
		g, _ := gateOf(w, tc.records...)
		g.Said = spoken{handOver(), {Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: shaA}}}
		why, err := g.HoldsClose(t.Context(), demoTask())
		require.NoError(t, err)
		assert.Empty(t, why, name)
	}
}

// The verdict was stored before the commit was known to be of another task. It is said
// once, and neither the first try nor a repeat moves the task, puts it back in review or
// wakes the merge.
func TestFinish_AVerdictAtACommitOfAnotherTask(t *testing.T) {
	for _, verdict := range []string{taskmodel.ReviewBack, taskmodel.ReviewOK} {
		d := newDesk(tasktier.HoldsBoth)
		d.settle(verdict)
		d.prs = []deliverymodel.PR{openPR(2, d.r.SHA)}
		aside := func(_ context.Context, _ *Record, rv *taskmodel.Review) error { rv.SetAside(); return nil }
		e := &Effects{Records: d, Tasks: deskTasks{d}, Said: d, Deliveries: d, Merge: d, Owner: d, OKStands: aside}
		for range 2 {
			require.NoError(t, e.Finish(t.Context(), d.r.ID))
			assert.Empty(t, d.moves, verdict)
			assert.Zero(t, d.restored, verdict)
			assert.Empty(t, d.again, verdict)
			require.Len(t, d.reviews, 1)
			assert.Equal(t, verdict, d.reviews[0].Verdict)
			assert.True(t, d.reviews[0].Foreign)
			assert.True(t, d.r.Finished)
			assert.False(t, d.r.HoldsMerge() || d.r.HoldsClose())
		}
	}
}

// A verdict that was set aside is no review of the commit once that is work of the task.
func TestMergeHold_ASetAsideReviewIsNone(t *testing.T) {
	for _, state := range []string{StateBack, StateOK} {
		aside := rec(shaA, state)
		aside.Holds, aside.Verdict = tasktier.HoldsBoth, &taskmodel.Review{Verdict: taskmodel.ReviewOK, Foreign: true, Late: true}
		g, asked := gateOf(besideAnother(taskmodel.CommitRef{SHA: shaA}), aside)
		hold, err := g.MergeHold(t.Context(), demoTask(), "acme/shop", shaA, nil)
		require.NoError(t, err)
		assert.Contains(t, hold.Why, "has not started yet", state)
		assert.Len(t, *asked, 1, state)
		why, err := g.HoldsClose(t.Context(), demoTask())
		require.NoError(t, err)
		assert.NotEmpty(t, why, state)
	}
}

// Advice that sent the hand-over back moved nothing. Once it holds, its end is
// acted on again.
func TestAReviewThatIsOverAndHoldsNowIsFinishedAgain(t *testing.T) {
	w := &world{
		gates: true, repos: []string{"acme/shop"}, report: handOver(taskmodel.CommitRef{SHA: shaA}),
		commits:   map[string][]Commit{"acme/shop": {{SHA: shaA, At: noon}}},
		reactions: []tasktier.Reaction{{Review: tasktier.ReviewCheck, Holds: tasktier.HoldsNone}},
	}
	task := demoTask()
	plan := func() []*Record {
		got, err := w.planner().Plan(t.Context(), task, "alice", nil, true)
		require.NoError(t, err)
		return got
	}
	require.Len(t, plan(), 1)
	w.stored[0].State = StateBack
	assert.Empty(t, plan(), "advice")
	w.every = true
	assert.Len(t, plan(), 1)
	assert.Equal(t, tasktier.HoldsBoth, w.stored[0].Holds)
	w.stored[0].State = StateOK
	assert.Empty(t, plan())
	assert.Len(t, w.stored, 1, "no second review")
}
