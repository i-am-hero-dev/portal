package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
	runmodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// revoked asks twice for a run whose grant is gone: the first ask writes the run and the
// lane, the second finds them written and asks for the grant again.
func (r *rig) revoked(l *model.Lane, epoch int64) {
	r.t.Helper()
	for range 2 {
		r.authorizes(l, epoch, false)
		require.ErrorIs(r.t, r.svc.Authorize(r.ctx, alice, l.RunID, machine, epoch), repair.ErrRevoked)
		l.Phase = model.Started
	}
}

// A session claims after the look read the task as free and before the lane is won. While
// it holds the task no run is made, and none starts after the release.
func TestTakeover_ClaimBeforeTheLane(t *testing.T) {
	r := newRig(t)
	l := &model.Lane{}
	r.free(nil, "h1")
	r.mayRun(nil).Run(then(func() {
		r.now = r.now.Add(time.Second)
		r.reserve(l, true)
		r.read(r.claimed()) // deleted?
		r.current(at("h1"))
		r.grant(l, false)
		r.read(r.claimed())
		r.drops(l, false) // the run of the day is given back
		r.silent(l, 1, r.claimed())
	}))
	_, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.ErrorIs(t, err, repair.ErrEnded)
	r.sweep()
}

// A write of a claim that was decided before the lane was won lands after the lease. Its
// times are older than the lane, and the claim is gone again before the runner asks.
// The late claim and renewal: task storage TestStartRepair_NotAfterATakeover, "late renewal".
func TestTakeover_DelayedWrites(t *testing.T) {
	r := newRig(t)
	r.revoked(r.lane(model.Made), 1)
}

// A renewal that lands after the agent started is refused, as a claim is.
// The refused renewal: task storage TestStartRepair_KeepsSessionsOut.
func TestTakeover_DelayedRenewalAfterStart(t *testing.T) {
	r := newRig(t)
	r.authorizes(r.lane(model.Made), 1, true)
	require.NoError(t, r.svc.Authorize(r.ctx, alice, r.run, machine, 1))
}

// A person's save puts the task on hold or moves it, and another one brings it back.
// The saves themselves: task storage TestStartRepair_NotAfterATakeover, "moved and back".
func TestTakeover_HoldThroughUpdate(t *testing.T) {
	r := newRig(t)
	r.revoked(r.lane(model.Made), 1)
}

// The start came first. A hold is recorded and stops nothing: the runner that lost the
// answer asks again and goes on, one of another epoch does not, no session can claim, and
// the end of the run sends nothing back over the hold.
func TestTakeover_HoldAfterStart(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.authorizes(l, 1, true)
	require.NoError(t, r.svc.Authorize(r.ctx, alice, r.run, machine, 1))
	l.Phase = model.Started
	r.authorizes(l, 1, true)
	require.NoError(t, r.svc.Authorize(r.ctx, alice, r.run, machine, 1))
	r.byRun(l)
	r.exec(l, machine, 2, false)
	require.ErrorIs(t, r.svc.Authorize(r.ctx, alice, r.run, machine, 2), repair.ErrRevoked)
	r.ended(l)
	r.silent(l, 1, r.held())
	require.NoError(t, r.svc.Ended(r.ctx, alice, r.run))
}

// Two callers bring one lane on. The slow one stalls before its grant while the other one
// makes the run, a runner leases it, and a session claims and releases. The run id gets no
// second grant.
func TestGrant_OncePerRun(t *testing.T) {
	r := newRig(t)
	l, run := &model.Lane{}, &runmodel.Run{}
	r.free(nil, "h1")
	r.mayRun(nil)
	r.reserve(l, true)
	r.read(r.review()) // deleted?
	r.current(at("h1"))
	r.grant(l, false).Run(then(func() {
		r.byRun(l)
		r.makes(l, "h1")
		r.inserts(l, run, "h1")
		require.NoError(t, r.svc.Ended(r.ctx, alice, l.RunID))
		had := r.review()
		had.Repair = &taskmodel.Repair{}
		had.Repair.Runs = append(had.Repair.Runs, l.RunID)
		r.read(had)
		// The drop of the slow one loses to the made lane, whose run is leased by now.
		r.lanes.EXPECT().Drop(anyCtx, of(l)).Return(false, nil).Once()
		r.byRun(l)
		r.read(r.review())
		r.runRead(r.stored(l, runmodel.RunPreparing))
	}))
	id, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.NoError(t, err, "its run holds the lane until it ends")
	assert.Equal(t, l.RunID, id)
	assert.Equal(t, 2, r.watched)
	r.revoked(l, 1)
}
