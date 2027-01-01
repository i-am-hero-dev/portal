package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
	runmodel "iamhero.dev/internal/runner/model"
)

// failsToLook ends the run of l after a push to head, and the judgement of head fails.
func (r *rig) failsToLook(l *model.Lane, head string) {
	r.t.Helper()
	r.ended(l)
	r.judges(l, 1, head, assert.AnError)
	require.ErrorIs(r.t, r.svc.Ended(r.ctx, alice, l.RunID), assert.AnError)
}

// waiting is the done lane of l whose head is still to judge.
func waiting(l *model.Lane, head string) *model.Lane {
	done := copyOf(l)
	done.Phase, done.Look = model.Done, head
	return done
}

// One run of the day is left. A pauses in the budget; B admits the same head and takes the
// last run; A gets B's run, not a refusal.
func TestAdmit_TheLastRunGoesToOneOfTwoLooks(t *testing.T) {
	r := newRig(t)
	first, _ := r.admitsAt(nil, "h0")
	_, err := r.svc.Admit(r.ctx, r.ask("h0"))
	require.NoError(t, err)
	r.ended(first)
	r.judges(first, 1, "h1", nil)
	require.NoError(t, r.svc.Ended(r.ctx, alice, first.RunID))

	done := r.lane(model.Done)
	var b *model.Lane
	r.free(done, "h1")
	r.mayRun(nil).Run(then(func() {
		var run *runmodel.Run
		b, run = r.admitsAt(done, "h1")
		_, err := r.svc.Admit(r.ctx, r.ask("h1"))
		require.NoError(t, err)
		r.reserve(&model.Lane{}, false)
		r.get(b)
		r.read(r.review())
		r.runRead(run)
	}))
	a, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.NoError(t, err)
	assert.Equal(t, b.RunID, a)
}

// The judgement of a newer head fails after the lane was finished: the head stays on the
// lane and the sweep judges it, once it went through no more.
func TestHandoff_AFailedLookIsTriedAgain(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.failsToLook(l, "h2") // the lane is finished with h2 still to judge
	mock.InOrder(r.look("h2", nil), r.looked(l, "h2"))
	r.sweep(waiting(l, "h2"))
	r.sweep() // judged: the sweep finds nothing
}

// A newer head waits for its judgement (the look failed) and the pull request moves on
// again: the head of now gets its run, it is not refused as if the day were used up.
func TestAdmit_ANewerHeadThanTheWaitingLook(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.failsToLook(l, "h2")
	next, _ := r.admitsAt(waiting(l, "h2"), "h3")
	_, err := r.svc.Admit(r.ctx, r.ask("h3"))
	require.NoError(t, err)
	assert.Equal(t, "h3", next.Head)
}

// A crash after the registration, before made: the sweep registers the run again. The first
// registration stands (a replay cannot turn it into a review), and the day counts the real
// cost of the run once, as work.
func TestSpend_ReplayFromReserved(t *testing.T) {
	r := newRig(t)
	l, run := r.lane(model.Reserved), &runmodel.Run{}
	r.makes(l, "h1") // the registration carries the time of the lane, not of the sweep
	r.inserts(l, run, "h1")
	r.sweep(copyOf(l))
	assert.Equal(t, model.Made, l.Phase)
}

// The runner passed the lease and the lane but stalls before the task's start fence; the
// run ends and is handed over meanwhile. The late start is refused, no fence stays, and a
// session can claim the task.
func TestAuthorize_AStartAfterTheEndIsRefused(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.byRun(l)
	r.exec(l, machine, 1, true)
	r.move(l, model.Started, true, model.Made)
	r.start(l, false).Run(then(func() {
		started := copyOf(l)
		started.Phase = model.Started
		r.byRun(started)
		r.runRead(r.ran(l, 1, runmodel.RepairFailed, "the runner was stopped"))
		r.move(l, model.Ending, true, model.Made, model.Started)
		r.sendsBack(l, 1, "h1")
		require.NoError(t, r.svc.Ended(r.ctx, alice, r.run))
	}))
	require.ErrorIs(t, r.svc.Authorize(r.ctx, alice, r.run, machine, 1), repair.ErrRevoked)
}
