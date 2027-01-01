package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
	runmodel "iamhero.dev/internal/runner/model"
)

// timesOut is the sweep past the deadline of a queued run: cancelled, then handed over.
func (r *rig) timesOut() {
	r.t.Helper()
	l := r.lane(model.Made)
	r.now = r.now.Add(model.Timeout)
	r.read(r.review()) // deleted?
	r.cancels(l)
	r.move(l, model.Ending, true, model.Made, model.Started)
	r.sendsBack(l, 1, "h1")
	r.sweep(l)
}

// refusedStart is a runner that asks after something took the grant.
func (r *rig) refusedStart() {
	r.t.Helper()
	r.authorizes(r.lane(model.Made), 1, false)
	require.ErrorIs(r.t, r.svc.Authorize(r.ctx, alice, r.run, machine, 1), repair.ErrRevoked)
}

// startsTwice is a start that the runner asks for again.
func (r *rig) startsTwice(epoch int64) {
	r.t.Helper()
	l := r.lane(model.Made)
	for range 2 {
		r.authorizes(l, epoch, true)
		require.NoError(r.t, r.svc.Authorize(r.ctx, alice, r.run, machine, epoch))
		l.Phase = model.Started
	}
}

// The timeout comes first: the late runner finds nothing to lease; one hand-over.
// That the lease then finds nothing: runner storage TestSetIfQueued_AgainstALease.
func TestTimeout_BeforeLease(t *testing.T) { newRig(t).timesOut() }

// The lease comes first: the timeout changes nothing, the lease wins while it is held.
func TestTimeout_AfterLease(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.now = r.now.Add(model.Timeout)
	r.watches(l, runmodel.RunPreparing)
	r.sweep(l)
	assert.Equal(t, 1, r.watched)
}

// A requeued run that no runner takes again ends at the first deadline: the service
// writes no deadline after the reservation.
// That a requeued run is cancelled too: runner storage TestSetIfQueued_AgainstALease.
func TestTimeout_RequeueKeepsTheDeadline(t *testing.T) { newRig(t).timesOut() }

// After a requeue the old epoch stays refused; the new grant may start.
func TestAuthorize_OldEpoch(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.byRun(l)
	r.exec(l, machine, 1, false)
	require.ErrorIs(t, r.svc.Authorize(r.ctx, alice, r.run, machine, 1), repair.ErrRevoked)
	r.authorizes(l, 2, true)
	require.NoError(t, r.svc.Authorize(r.ctx, alice, r.run, machine, 2))
}

// Once a runner may execute, an unconfirmed requeue cannot give the run to another epoch:
// the run is written before the task.
// The refused requeue: runner storage TestAuthorizeExec_BlocksTheRequeue.
func TestAuthorize_BlocksRequeue(t *testing.T) {
	r := newRig(t)
	r.authorizes(r.lane(model.Made), 1, true)
	require.NoError(t, r.svc.Authorize(r.ctx, alice, r.run, machine, 1))
}

// A stop asked while the runner prepared: the run may not start.
func TestAuthorize_StopAskedBeforeStart(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.byRun(l)
	r.exec(l, machine, 1, false)
	require.ErrorIs(t, r.svc.Authorize(r.ctx, alice, r.run, machine, 1), repair.ErrRevoked)
}

// A session claims after the lease, before the start: the claim wins, the runner that
// resumes cannot start.
// That a claim removes the grant: task storage TestStartRepair_NotAfterATakeover, "claim".
func TestTakeover_ClaimBeforeStart(t *testing.T) { newRig(t).refusedStart() }

// The claim is released again and a second look comes for the same head: the revocation
// stays, the old grant still cannot start.
func TestTakeover_ClaimIsSticky(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.get(l)
	r.watches(l, runmodel.RunPreparing)
	again, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.NoError(t, err, "the leased run still owns the lane until it ends")
	assert.Equal(t, r.run, again)
	r.refusedStart()
}

// The run started its agent: a session's claim is refused while it works.
// The refused claim: task storage TestStartRepair_KeepsSessionsOut.
func TestTakeover_ClaimAfterStart(t *testing.T) {
	r := newRig(t)
	r.authorizes(r.lane(model.Made), 1, true) // the lane and then the task say started
	require.NoError(t, r.svc.Authorize(r.ctx, alice, r.run, machine, 1))
}

// A hold after the lease, before the start: the run may not start.
// That a hold removes the grant: task storage TestStartRepair_NotAfterATakeover, "hold".
func TestTakeover_HoldBeforeStart(t *testing.T) { newRig(t).refusedStart() }

// A hold put on and lifted again before the runner resumes still refuses the start.
// That lifting gives nothing back: task storage TestStartRepair_NotAfterATakeover, "hold lifted".
func TestTakeover_LiftedHoldStillRevokes(t *testing.T) { newRig(t).refusedStart() }

// A person moved the task out of review after the lease: the run may not start.
// That a move removes the grant: task storage TestStartRepair_NotAfterATakeover, "moved".
func TestTakeover_MovedBeforeStart(t *testing.T) { newRig(t).refusedStart() }

// The answer of the start was lost and the runner asks again: the run goes on.
func TestAuthorize_LostAnswerIsAskedAgain(t *testing.T) { newRig(t).startsTwice(1) }

// A leased run whose task a session took is watched until it ends, by every sweep.
func TestRecover_WatchesARevokedLeasedRun(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	for range 2 {
		r.read(r.claimed()) // deleted?
		r.runRead(r.stored(l, runmodel.RunPreparing))
		r.sweep(l)
	}
	assert.Equal(t, 2, r.watched, "the lease wins until the run ends")
}
