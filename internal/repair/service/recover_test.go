package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/repair/model"
	runmodel "iamhero.dev/internal/runner/model"
)

// afterACrash is the sweep that brings a bare reservation to a queued, watched run.
func (r *rig) afterACrash() (*model.Lane, *runmodel.Run) {
	r.t.Helper()
	l, run := r.lane(model.Reserved), &runmodel.Run{}
	r.makes(l, "h1")
	r.inserts(l, run, "h1")
	r.sweep(copyOf(l))
	return l, run
}

// A crash after the reservation: the sweep registers, moves to made, inserts and watches.
func TestRecover_AfterAdmit(t *testing.T) {
	r := newRig(t)
	l, run := r.afterACrash()
	assert.Equal(t, r.run, run.ID)
	assert.Equal(t, model.Made, l.Phase)
	assert.Equal(t, 1, r.watched)
}

// A crash after the insert, before the watch: the sweep makes no second run and starts the
// watch, at every sweep (it is safe twice).
func TestRecover_WatchesAgain(t *testing.T) {
	r := newRig(t)
	l, run := r.admits()
	for range 2 {
		r.read(r.review())
		r.runRead(run)
		r.sweep(l)
	}
	assert.Equal(t, 3, r.watched)
}

// A crash after the run was inserted, then a runner leased it, a session claimed (revoked)
// and the runner ended the refused run: the sweep ends the reservation and hands over once,
// instead of watching a run that is over.
func TestRecover_EndsARevokedRun(t *testing.T) {
	r := newRig(t)
	r.refusedStart()
	l := r.lane(model.Started)
	r.runRead(r.ran(l, 1, runmodel.RepairRefused, reasonRefused))
	r.move(l, model.Ending, true, model.Made, model.Started)
	r.silent(l, 1, r.claimed()) // the session holds the task: nothing is sent back
	r.sweep(l)                  // no Drop: a made run stays counted
}

// The sweep, the insert and the admission register the run once, as work with its real
// cost, and no review spend.
func TestSpend_Once(t *testing.T) {
	r := newRig(t)
	l, run := r.afterACrash()
	r.read(r.review())
	r.runRead(run)
	r.sweep(l)
	r.get(l)
	r.read(r.review())
	r.runRead(run)
	id, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.NoError(t, err)
	assert.Equal(t, r.run, id)
}

// Every unfinished repair is reached, however many there are.
func TestRecover_AllReservations(t *testing.T) {
	r := newRig(t)
	lanes := make([]*model.Lane, 230)
	r.now = r.now.Add(model.Timeout)
	for i := range lanes {
		l := r.lane(model.Reserved)
		l.RunID, l.PR = bson.NewObjectID(), i+1
		lanes[i] = l
		r.read(r.review()) // deleted?
		r.drops(l, false)
		r.sendsBack(l, 1, "h1") // each one, past its deadline with no run, is handed over
	}
	r.sweep(lanes...)
}
