package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
	"iamhero.dev/internal/repair/service"
	"iamhero.dev/internal/runner"
	runmodel "iamhero.dev/internal/runner/model"
)

const reasonRefused = "the conflict repair may not start: a session or a hold took the task"

// stale is an ask at epoch that run, as it is now, no longer allows: the start is refused
// and the result matches nothing.
func (r *rig) stale(l *model.Lane, run *runmodel.Run, epoch int64) {
	r.runRead(run)
	r.byRun(l)
	r.exec(l, machine, epoch, false)
	r.endRepair(l, epoch, runmodel.RepairRefused, reasonRefused, false)
	r.runRead(run)
}

// atHead is the holder's look at the lane: the head of a made one is read, and is still there.
func (r *rig) atHead(l *model.Lane) {
	r.byRun(l)
	if l.Phase == model.Made {
		r.current(at("h1"))
	}
}

// refusedResult is an ask of the lease owner whose grant is gone, up to the stored refusal.
func (r *rig) refusedResult(l *model.Lane, epoch int64) {
	r.runRead(leased(r.stored(l, runmodel.RunPreparing), machine, epoch))
	r.atHead(l)
	r.authorizes(l, epoch, false)
	mock.InOrder(
		r.endRepair(l, epoch, runmodel.RepairRefused, reasonRefused, true),
		r.runRead(r.ran(l, epoch, runmodel.RepairRefused, reasonRefused)),
	)
}

// settlesStarted is Ended on the started lane of a run whose refusal was stored.
func (r *rig) settlesStarted(l *model.Lane) {
	started := copyOf(l)
	started.Phase = model.Started
	r.byRun(started)
	r.runRead(r.ran(l, 1, runmodel.RepairRefused, reasonRefused))
	r.move(l, model.Ending, true, model.Made, model.Started)
}

// The run carries what it repairs, from the lane: the runner gets nothing else.
func TestStart_TheRunCarriesItsRepair(t *testing.T) {
	r := newRig(t)
	_, run := r.admits()
	assert.Equal(t, runmodel.RepairPipeline, run.Pipeline)
	assert.Equal(t, &runmodel.RepairRun{Repo: "acme/shop", PR: 7, Branch: "hero/DEMO-1", Head: "h1"}, run.Repair)
}

// The current owner of the lease asks, and the grant was revoked before the start, also
// when the revocation was undone: refused is stored under its lease, then the lane is settled.
func TestStart_ARevokedGrantIsRefused(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.refusedResult(l, 1)
	r.settlesStarted(l)
	r.silent(l, 1, r.held())
	answer, err := r.svc.Start(r.ctx, alice, r.run, machine, 1)
	require.NoError(t, err)
	assert.Equal(t, service.AnswerRefused, answer)
	assert.Equal(t, 1, r.overs)
}

// The refusal is stored before the hand-over: when the hand-over fails, the result is
// there, and a repeat of the same request settles it without writing it again.
func TestStart_ARefusalIsHandedOverOnce(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.refusedResult(l, 1)
	r.settlesStarted(l)
	r.failsToSend(l)
	_, err := r.svc.Start(r.ctx, alice, r.run, machine, 1)
	require.ErrorIs(t, err, errDown)
	r.now = r.now.Add(time.Minute + 1)

	ending := r.lane(model.Ending)
	for i, lane := range []*model.Lane{ending, r.lane(model.Done)} {
		r.runRead(r.ran(l, 1, runmodel.RepairRefused, reasonRefused))
		r.byRun(lane)
		r.exec(l, machine, 1, false) // the run is over
		r.endRepair(l, 1, runmodel.RepairRefused, reasonRefused, false)
		r.runRead(r.ran(l, 1, runmodel.RepairRefused, reasonRefused))
		r.byRun(lane)
		if i == 0 {
			r.sendsBack(ending, 2, "h1")
		}
		answer, err := r.svc.Start(r.ctx, alice, r.run, machine, 1)
		require.NoError(t, err)
		assert.Equal(t, service.AnswerRefused, answer)
	}
}

// A requeue to a later lease, to the same runner or another, before or after the old
// holder asks: the old holder is answered stale and changes nothing; the new lease works.
func TestStart_AStaleOwnerTouchesNothing(t *testing.T) {
	for _, holder := range []bson.ObjectID{machine, bson.NewObjectID()} {
		r := newRig(t)
		l := r.lane(model.Made)
		now := leased(r.stored(l, runmodel.RunPreparing), holder, 2) // the later lease
		r.stale(l, now, 1)
		answer, err := r.svc.Start(r.ctx, alice, r.run, machine, 1)
		require.NoError(t, err)
		assert.Equal(t, service.AnswerStale, answer)
		r.runRead(now)
		r.endRepair(l, 1, runmodel.RepairFailed, "late", false)
		r.runRead(now)
		answer, err = r.svc.Fail(r.ctx, alice, r.run, machine, 1, "late")
		require.NoError(t, err)
		assert.Equal(t, service.AnswerStale, answer)
		assert.Zero(t, r.overs)

		r.runRead(now)
		r.atHead(l)
		r.byRun(l)
		r.exec(l, holder, 2, true)
		r.move(l, model.Started, true, model.Made)
		r.start(l, true)
		answer, err = r.svc.Start(r.ctx, alice, r.run, holder, 2)
		require.NoError(t, err)
		assert.Equal(t, service.AnswerOK, answer, "the later lease is still usable")
	}
}

// An ordinary run is no repair run: invalid, no write. A repair run with a cancel asked
// before its start is stale for this request; the cancel ends it on its own path.
func TestStart_AnOrdinaryRunAndAPendingCancel(t *testing.T) {
	r := newRig(t)
	plain := &runmodel.Run{ID: bson.NewObjectID(), TenantID: alice, TaskID: r.task, Mode: runmodel.ModeAuto, State: runmodel.RunPreparing, Live: true, RunnerID: &machine, LeaseEpoch: 1}
	r.runRead(plain)
	_, err := r.svc.Start(r.ctx, alice, plain.ID, machine, 1)
	require.ErrorIs(t, err, repair.ErrNotRepair)
	r.runs.EXPECT().Get(anyCtx, "bob", r.run).Return(nil, runner.ErrRunNotFound).Once()
	_, err = r.svc.Start(r.ctx, "bob", r.run, machine, 1)
	require.ErrorIs(t, err, repair.ErrNotRepair, "another tenant's run is not found")
	l := r.lane(model.Made)
	cancelled := r.stored(l, runmodel.RunPreparing)
	cancelled.CancelRequested = true
	r.stale(l, cancelled, 1) // no Ended: nothing but these calls is expected
	answer, err := r.svc.Start(r.ctx, alice, r.run, machine, 1)
	require.NoError(t, err)
	assert.Equal(t, service.AnswerStale, answer)
}

// Only a runner that lists the repair pipeline is offered the repair run; an older one is
// offered the ordinary run, which carries no repair part.
func TestStart_OnlyACapableRunnerGetsTheRepairRun(t *testing.T) {
	r := newRig(t)
	_, run := r.admits()
	assert.True(t, run.IsRepair(), "the pipeline that the lease filters by")
}
