package testtrain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
)

func TestPlan_AKindThatDidNotPassIsKept(t *testing.T) {
	both := []string{"browser 0", "integration 0"}
	for state, want := range map[string][]string{
		testtrain.Failed: both, testtrain.Broken: both, testtrain.Running: both, testtrain.Passed: {"integration 0"},
	} {
		t.Run(state, func(t *testing.T) {
			d, older := newDesk(t), has(asks(shaA), shaA)
			d.replaces(&older, want, jobOf(&older, browser, state), jobOf(&older, integration, testtrain.Passed))
			assert.True(t, d.stored[0].Stale)
		})
	}
}

// replaces plans shaB, which changes only Go, over the older commit with these jobs.
func (d *desk) replaces(older *testtrain.Train, want []string, js ...testtrain.Job) {
	d.t.Helper()
	d.readsPlan(planOf(*older))
	d.readsRepo(shaB, true, goes)
	d.readsJobs(older.SHA, js...)
	d.readsJobs(shaB)
	d.stores(nil)
	d.adds(shaB, want...)
	d.readsJobs(shaB)
	d.leaves()
	d.plan(asks(shaB))
}

// The store then drops the jobs of the replaced commit that no machine has yet.
func TestPlan_ANewerCommitReplacesTheWaitingJobs(t *testing.T) {
	d, older := newDesk(t), has(asks(shaA), shaA)
	d.replaces(&older, []string{"browser 0", "integration 0"}, jobOf(&older, browser, testtrain.Running), jobOf(&older, integration, testtrain.Waiting))
	require.Len(t, d.now.Trains, 2)
	assert.True(t, d.now.Trains[0].Stale)
	assert.False(t, d.now.Trains[1].Stale)

	d = newDesk(t)
	b := asks(shaB)
	b.Keep = map[string][]string{shop: {shaA}} // the head of another pull request
	d.readsPlan(planOf(older))
	d.readsRepo(shaB, true, goes)
	d.readsJobs(shaB)
	d.stores(nil)
	d.adds(shaB, "integration 0")
	d.readsJobs(shaB)
	d.leaves()
	d.plan(b)
	assert.False(t, d.now.Trains[0].Stale)
}

func TestPlan_HandedOverAgain(t *testing.T) {
	d, a := newDesk(t), asks(shaA)
	tr := has(a, shaA)
	red, green := jobOf(&tr, browser, testtrain.Failed), jobOf(&tr, integration, testtrain.Passed)
	d.readsPlan(planOf(tr))
	d.stores(nil)
	d.adds(shaA, "browser 0", "integration 0") // they are there already
	d.readsJobs(shaA, red, green)
	d.leaves()
	assert.Empty(t, d.plan(a), "a retry, or a second look at the same hand-over")

	again := asks(shaA)
	d.kinds[0].Command = "make e2e-fixed"
	d.readsPlan(planOf(tr))
	d.readsRepo(shaA, true, page)
	d.readsJobs(shaA, red, green)
	d.stores(nil)
	d.adds(shaA, "browser 1", "integration 0")
	d.readsJobs(shaA, red, green)
	d.leaves()
	assert.Empty(t, d.plan(again))
	assert.Equal(t, "make e2e-fixed", d.added[0].Command)
	require.Len(t, d.stored, 1)
	assert.Equal(t, again.HandOver, d.stored[0].HandOver)
	assert.Equal(t, tr.ID, d.stored[0].ID)

	d.readsPlan(planOf(d.stored...))
	d.stores(nil)
	d.adds(shaA, "browser 1", "integration 0")
	d.readsJobs(shaA, red, jobOf(&d.stored[0], browser, testtrain.Passed), green)
	d.leaves()
	assert.Len(t, d.plan(again), 1)
	assert.NotEqual(t, bson.NilObjectID, d.stored[0].HandOver)
}

// The failure moved the task, which is a round too. A retry of the plan is no hand-over.
func TestPlan_ARetryAfterTheBackRunsNothing(t *testing.T) {
	s := handedOver(t)
	red, green := s.failed(), s.job(integration, testtrain.Passed)
	s.reads(s.plan(), red, green)
	s.hears(red, green)
	s.asksToMove(s.plan(red, green), true)
	require.Equal(t, testtrain.Over, s.look())
	require.Equal(t, taskmodel.StatusInProgress, s.task.Status)

	d, a := newDesk(t), asks(shaA)
	a.HandOver, a.Round, a.InReview = s.train.HandOver, s.task.Round(), false
	d.readsPlan(planOf(s.train))
	d.stores(nil)
	d.adds(shaA, "browser 0", "integration 0")
	d.readsJobs(shaA, red, green)
	d.leaves()
	assert.Empty(t, d.plan(a))
}

// The task was moved out of review and back without a report.
func TestPlan_AnotherRoundRunsAgain(t *testing.T) {
	d, a := newDesk(t), asks(shaA)
	tr := has(a, shaA)
	js := []testtrain.Job{jobOf(&tr, browser, testtrain.Broken), jobOf(&tr, integration, testtrain.Waiting)}
	a.Round = 2
	d.readsPlan(planOf(tr))
	d.readsRepo(shaA, true, page)
	d.readsJobs(shaA, js...)
	d.stores(nil)
	d.adds(shaA, "browser 1", "integration 0")
	d.readsJobs(shaA, js...)
	d.leaves()
	d.plan(a)
	assert.Equal(t, 2, d.stored[0].Round)
}

// The push was undone, and the review of the earlier commit is over: no head is tested, and
// the commit that was pushed does not count any more.
func TestPlan_BackToACommitWhoseReviewIsOver(t *testing.T) {
	for keep, stale := range map[string]bool{shop: true, "acme/site": false} { // another repo says nothing
		t.Run(keep, func(t *testing.T) {
			d, first, pushed := newDesk(t), has(asks(shaA), shaA), has(asks(shaB), shaB)
			first.Stale = true
			a := asks()
			a.Keep, a.HandOver = map[string][]string{keep: {shaA}}, pushed.HandOver
			d.readsPlan(planOf(first, pushed))
			d.stores(nil)
			d.leaves()
			d.plan(a)
			assert.Equal(t, stale, d.now.Trains[1].Stale)
		})
	}
}

// A newer planner began after this one: what this one read may be old.
func TestPlan_ReplacedByANewerOne(t *testing.T) {
	d := newDesk(t)
	d.readsPlan(planOf())
	d.readsRepo(shaA, true, goes)
	d.readsJobs(shaA)
	d.stores(testtrain.ErrReplaced)
	_, err := d.tries(asks(shaA))
	require.ErrorIs(t, err, testtrain.ErrReplaced)
	assert.Empty(t, d.added)
	assert.Zero(t, d.watched)
}
