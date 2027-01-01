package reaction

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

var shaD = strings.Repeat("d4", 20)

// The report from before the push names shaA. shaA is the head once more, so it waits again.
func TestQuiet_BackToAnEarlierHead(t *testing.T) {
	w := inReview(t)
	w.steps(happens{
		0:           func(env *testEnv) { w.pushTo(env, 7, shaB) },
		time.Minute: func(env *testEnv) { w.pushTo(env, 7, shaA) },
		2 * time.Minute: func(env *testEnv) {
			assert.NotEmpty(t, w.gate(shaA))
			w.nothingYet(env)
		},
		time.Minute + justBefore: w.nothingYet,
	})
	assert.Equal(t, []time.Duration{time.Minute + Grace}, w.startedAt)
	assert.Equal(t, []string{shaA}, w.planned())
}

func TestQuiet_TwoPullRequests(t *testing.T) {
	w := inReview(t)
	eight := w.record.PRs[0]
	eight.Number, eight.HeadSHA = 8, shaD
	w.record.PRs = append(w.record.PRs, eight)
	w.commits["acme/shop"] = append(w.commits["acme/shop"], Commit{SHA: shaD, At: noon.Add(3 * time.Hour)})
	w.steps(happens{
		0:               func(env *testEnv) { w.pushTo(env, 7, shaB) },
		2 * time.Minute: func(env *testEnv) { w.pushTo(env, 8, shaC) },
		justBefore:      w.nothingYet,
		Grace + time.Second: func(*testEnv) {
			assert.Equal(t, []string{shaB}, w.planned(), "the push to the other one does not hold it up")
		},
	})
	assert.Equal(t, []time.Duration{Grace, 2*time.Minute + Grace, 2*time.Minute + Grace}, w.startedAt, "the second plan finds the review of the first, which goes on")
	assert.Equal(t, []string{shaB, shaC}, w.planned())
	assert.False(t, w.stored[0].Stale)
}

// A plan that somebody asks for while the head waits, such as one more look at the last hand-over.
func TestQuiet_ThePlanLeavesTheOldCommitOut(t *testing.T) {
	w := inReview(t)
	w.now = func() time.Time { return noon.Add(time.Hour) }
	w.stored = []*Record{{TaskID: w.task.ID, Repo: "acme/shop", SHA: shaD, Review: "check", State: StateRequested}}
	w.head(7, shaB)
	require.NoError(t, w.plan(t.Context(), PlanInput{TenantID: "alice", Person: "alice"}))
	assert.Equal(t, []string{shaD}, w.planned(), "neither the replaced commit nor the one that waits")
	assert.False(t, w.stored[0].Stale)
	require.NoError(t, w.plan(t.Context(), PlanInput{TenantID: "alice", Person: "alice", Head: &Head{Repo: "acme/shop", SHA: shaA}}))
	assert.Len(t, w.stored, 1, "also when a late look of the gate names it")

	w.record.PRs[0].HeadAt = noon.Add(time.Hour - Grace)
	require.NoError(t, w.plan(t.Context(), PlanInput{TenantID: "alice", Person: "alice"}))
	assert.Contains(t, w.planned(), shaB, "the wait is over")
}

func TestQuiet_AnOldRecord(t *testing.T) {
	w := inReview(t)
	w.openPR(shaB) // without the time of the push
	require.NoError(t, w.plan(t.Context(), PlanInput{TenantID: "alice", Person: "alice"}))
	assert.Contains(t, w.planned(), shaB)
}

// The word about a push came after its hand-over was planned: the plan that is asked for then
// settles, or the review of the commit would not start when its tests pass.
func TestQuiet_TheTestsOfAHandOverAreSettled(t *testing.T) {
	pr := openPR(7, shaB)
	pr.Branch, pr.OldHeads, pr.HeadAt = "hero/DEMO-1", []string{shaA}, utc.Now()
	p := newPlanned(&world{every: true, report: handOver(taskmodel.CommitRef{SHA: shaB}), record: &deliverymodel.Delivery{PRs: []deliverymodel.PR{pr}}})
	p.handOver(t)
	assert.Equal(t, []int64{1}, p.l.done)
	assert.Len(t, p.w.stored, 1)
}

// The results of older tests must not count for a commit that waits.
func TestQuiet_ItsTestsStayUnknown(t *testing.T) {
	for _, every := range []bool{true, false} {
		pr := openPR(7, shaB)
		pr.Branch, pr.OldHeads, pr.HeadAt = "hero/DEMO-1", []string{shaA}, utc.Now()
		p := newPlanned(&world{every: every, report: handOver(taskmodel.CommitRef{SHA: shaA}), record: &deliverymodel.Delivery{PRs: []deliverymodel.PR{pr}}})
		p.handOver(t)
		assert.Empty(t, p.l.done, "still to be planned")
		assert.Empty(t, p.w.stored)
		p.w.record.PRs[0].HeadAt = utc.Now().Add(-Grace)
		p.handOver(t)
		assert.Equal(t, []int64{1}, p.l.done)
	}
}

func TestPlanInputKeepsTheHeadWhoseWaitIsOver(t *testing.T) {
	quiet, asked := &Head{Repo: "acme/shop", SHA: shaB, Quiet: true}, &Head{Repo: "acme/shop", SHA: shaB}
	assert.Same(t, quiet, PlanInput{Head: asked}.withEarlier(&PlanInput{Head: quiet}).Head)
	assert.Same(t, quiet, PlanInput{Head: quiet}.withEarlier(&PlanInput{Head: asked}).Head)
	assert.Same(t, asked, PlanInput{}.withEarlier(&PlanInput{Head: asked}).Head)
	assert.Nil(t, PlanInput{}.withEarlier(&PlanInput{}).Head)
}

func TestPushLine(t *testing.T) {
	at := func(m int) time.Time { return noon.Add(time.Duration(m) * time.Minute) }
	l := newLine(&Push{Repo: "acme/shop", SHAs: []string{shaA}, At: at(0)})
	l.add(&Push{Repo: "Acme/Shop", SHAs: []string{shaA}, At: at(2)})
	assert.Equal(t, at(3), l.next, "the event came again")
	l.next = at(9) // it is looked at again later
	l.add(&Push{Repo: "acme/shop", SHAs: []string{shaB}, At: at(4)})
	assert.Equal(t, at(7), l.next)
	assert.Len(t, l.pushes, 2)
	assert.True(t, l.of(&Push{Repo: "ACME/shop"}))
	assert.False(t, l.of(&Push{Repo: "acme/shop", PR: 7}))
	assert.False(t, l.of(&Push{Repo: "acme/app"}))
}

// A back that comes during the wait does not say anything about a push from before it: that
// one gets what the project asks for, and is no answer to the back.
func TestQuiet_ABackAfterThePush(t *testing.T) {
	for name, tc := range map[string]struct {
		every bool
		of    string // the commit that was sent back
		want  []string
	}{
		"of the replaced commit": {every: true, of: shaA, want: []string{shaB}},
		"of other work":          {every: true, of: shaD, want: []string{shaB}},
		"of the pushed commit":   {every: true, of: shaB},
		"no review is asked for": {of: shaA},
	} {
		t.Run(name, func(t *testing.T) {
			w := inReview(t)
			w.every = tc.every
			w.steps(happens{
				0:           func(env *testEnv) { w.pushTo(env, 7, shaB) },
				time.Minute: func(*testEnv) { w.sendBack(tc.of) },
				justBefore:  w.nothingYet,
			})
			assert.Equal(t, tc.want, w.planned())
		})
	}
}

// The author pushed and reported at once, and GitHub's word about the push came after that.
func TestQuiet_TheReportIsFasterThanThePush(t *testing.T) {
	w := inReview(t)
	w.steps(happens{
		0: func(env *testEnv) {
			w.report = handOver(taskmodel.CommitRef{SHA: shaB})
			w.report.CreatedAt = w.now().Add(-time.Second)
			w.pushTo(env, 7, shaB)
			require.NoError(t, w.plan(t.Context(), PlanInput{TenantID: "alice", Person: "alice"}))
			assert.Equal(t, started(shaB), w.launched)
		},
	})
	assert.Equal(t, started(shaB), w.launched)
}

func TestMovedToReviewAt(t *testing.T) {
	at := func(m int) time.Time { return noon.Add(time.Duration(m) * time.Minute) }
	tk := &taskmodel.Task{Status: taskmodel.StatusHold, HeldFrom: taskmodel.StatusReview, StatusHistory: []taskmodel.StatusChange{
		{To: taskmodel.StatusHold, ChangedAt: at(3)}, {To: taskmodel.StatusReview, ChangedAt: at(2), Auto: true}, {To: taskmodel.StatusReview, ChangedAt: at(1)},
	}}
	assert.Equal(t, at(1), movedToReviewAt(tk), "neither the hold nor a move of iamhero is a hand-over")
	tk.Status = taskmodel.StatusInProgress
	assert.Zero(t, movedToReviewAt(tk))
}

// Only the commit whose wait ended is marked, and a later plan changes no record.
func TestQuiet_TheRecordTellsWhoAsked(t *testing.T) {
	w := inReview(t)
	w.steps(happens{0: func(env *testEnv) { w.pushTo(env, 7, shaB) }})
	require.Len(t, w.stored, 1)
	assert.True(t, w.stored[0].Quiet)
	w.handOverNow(shaB)
	require.Len(t, w.stored, 1)
	assert.True(t, w.stored[0].Quiet)

	// Moved to review after the push, without a report: a plan that still says quiet is late.
	w = inReview(t)
	w.now = func() time.Time { return noon.Add(time.Hour) }
	w.head(7, shaB)
	w.move(taskmodel.StatusInProgress, noon.Add(time.Hour))
	w.move(taskmodel.StatusReview, noon.Add(time.Hour+time.Minute))
	quiet := PlanInput{TenantID: "alice", Person: "alice", Head: &Head{Repo: "acme/shop", SHA: shaB, Quiet: true}}
	require.NoError(t, w.plan(t.Context(), quiet))
	at := slices.IndexFunc(w.stored, func(r *Record) bool { return r.SHA == shaB })
	require.GreaterOrEqual(t, at, 0)
	assert.False(t, w.stored[at].Pushed || w.stored[at].PR != 0 || w.stored[at].Quiet, "handed over by the move")

	// The other way round: any plan after the wait knows that nobody handed the commit over.
	w = inReview(t)
	w.now = func() time.Time { return noon.Add(time.Hour) }
	w.head(7, shaB)
	w.now = func() time.Time { return noon.Add(2 * time.Hour) }
	require.NoError(t, w.plan(t.Context(), PlanInput{TenantID: "alice", Person: "alice"}))
	at = slices.IndexFunc(w.stored, func(r *Record) bool { return r.SHA == shaB })
	require.GreaterOrEqual(t, at, 0)
	assert.True(t, w.stored[at].Pushed || w.stored[at].PR != 0 || w.stored[at].Quiet)

	w = inReview(t)
	w.now = func() time.Time { return noon.Add(time.Hour) }
	w.handOverNow(shaA)
	require.Len(t, w.stored, 1)
	assert.False(t, w.stored[0].Pushed || w.stored[0].PR != 0 || w.stored[0].Quiet, "handed over")
}
