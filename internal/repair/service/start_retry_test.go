package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/repair/model"
	"iamhero.dev/internal/repair/service"
	runmodel "iamhero.dev/internal/runner/model"
)

// asks expects the answer want of Start by machine at epoch.
func (r *rig) asks(epoch int64, want string) {
	r.t.Helper()
	answer, err := r.svc.Start(r.ctx, alice, r.run, machine, epoch)
	require.NoError(r.t, err)
	assert.Equal(r.t, want, answer)
}

// A request failed after the first, the second or the third write of the start, or its ok
// was lost: the same request again finds each write done and answers ok; the grant was
// taken once. A request of an older lease is stale.
func TestStart_ALostAnswerIsAskedAgain(t *testing.T) {
	for name, phase := range map[string]string{
		"after the run": model.Made, "after the lane": model.Started, "after the grant": model.Started,
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			l := r.lane(phase)
			now := leased(r.stored(l, runmodel.RunPreparing), machine, 2)
			for range 2 {
				r.runRead(now)
				r.atHead(l)
				r.authorizes(l, 2, true) // a started lane is not moved again
				r.asks(2, service.AnswerOK)
				l.Phase = model.Started
			}
			r.stale(l, now, 1)
			r.asks(1, service.AnswerStale)
		})
	}
}

// The grant was taken, its ok lost, and the task put on hold before the retry, while the
// run is still preparing: the start came first, the retry is answered ok.
func TestStart_AHoldAfterTheGrantKeepsTheStart(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Started)
	r.runRead(r.stored(l, runmodel.RunPreparing))
	r.atHead(l)
	r.authorizes(l, 1, true) // the task's start finds itself; nothing else reads the task
	r.asks(1, service.AnswerOK)
}

// A report of the end that comes after a cancel: stale, the cancelled run is unchanged.
// The end of the current lease is stored once and handed over once.
func TestFail_LateAndRepeatedReports(t *testing.T) {
	const reason = "repair is not built yet"
	r := newRig(t)
	l := r.lane(model.Made)
	cancelled := r.stored(l, runmodel.RunPreparing)
	cancelled.CancelRequested = true
	r.runRead(cancelled)
	r.endRepair(l, 1, runmodel.RepairFailed, "late", false)
	r.runRead(cancelled)
	answer, err := r.svc.Fail(r.ctx, alice, r.run, machine, 1, "late")
	require.NoError(t, err)
	assert.Equal(t, service.AnswerStale, answer)
	assert.Zero(t, r.overs, "a stale lease ends nothing")

	r = newRig(t)
	l = r.lane(model.Made)
	failed := r.ran(l, 1, runmodel.RepairFailed, reason)
	for _, first := range []bool{true, false} {
		if first {
			r.runRead(r.stored(l, runmodel.RunPreparing))
		} else {
			r.runRead(failed) // the report before it ended the run
		}
		r.endRepair(l, 1, runmodel.RepairFailed, reason, first)
		r.runRead(failed)
		if first {
			r.byRun(l)
			r.read(r.review()) // deleted?
			r.runRead(failed)
			r.move(l, model.Ending, true, model.Made, model.Started)
			r.sendsBack(l, 1, "h1")
		} else {
			r.byRun(r.lane(model.Done))
		}
		answer, err = r.svc.Fail(r.ctx, alice, r.run, machine, 1, reason)
		require.NoError(t, err)
		assert.Equal(t, service.AnswerOK, answer)
	}
	assert.Equal(t, 2, r.overs, "its token is revoked and its end told, also on the retry")
}

// Two copies of the same request at once for a revoked grant: one write wins, the other
// reads it back; both are answered refused and the task is handed over once.
func TestStart_TwoRefusalsAtOnce(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.runRead(r.stored(l, runmodel.RunPreparing))
	r.atHead(l)
	r.authorizes(l, 1, false)
	r.endRepair(l, 1, runmodel.RepairRefused, reasonRefused, true).Run(then(func() {
		// The other copy asked before this write and finds it done.
		started := r.lane(model.Started)
		r.runRead(r.stored(l, runmodel.RunPreparing))
		r.atHead(started)
		r.byRun(started)
		r.exec(l, machine, 1, false)
		r.endRepair(l, 1, runmodel.RepairRefused, reasonRefused, false)
		r.runRead(r.ran(l, 1, runmodel.RepairRefused, reasonRefused))
		r.settlesStarted(l)
		r.sendsBack(l, 1, "h1")
		r.asks(1, service.AnswerRefused)
		r.runRead(r.ran(l, 1, runmodel.RepairRefused, reasonRefused))
		r.byRun(r.lane(model.Done))
	}))
	r.asks(1, service.AnswerRefused)
}
