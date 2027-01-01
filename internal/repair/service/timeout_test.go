package service_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
	runmodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/task"
)

var errTaken = errors.New("the id is taken")

// unbuilt is a look that made its lane and could not build the run.
func (r *rig) unbuilt() *model.Lane {
	r.t.Helper()
	l := &model.Lane{}
	r.buildErr = errors.New("no runner yet")
	r.free(nil, "h1")
	r.mayRun(nil)
	r.reserve(l, true)
	r.makes(l, "h1")
	r.missing(l)
	r.current(at("h1"))
	_, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.ErrorIs(r.t, err, r.buildErr)
	l.Phase = model.Made
	return l
}

// sweptDuringBuild is a creator whose reservation times out while it builds the run: the
// sweep takes the id with a terminal run and hands over; the creator inserts after it.
func (r *rig) sweptDuringBuild() (tomb, late *runmodel.Run) {
	r.t.Helper()
	l := &model.Lane{}
	tomb, late = &runmodel.Run{}, &runmodel.Run{}
	r.free(nil, "h1")
	r.mayRun(nil)
	r.reserve(l, true)
	r.makes(l, "h1")
	r.missing(l)
	r.build = func() {
		r.now = r.now.Add(model.Timeout)
		l.Phase = model.Made
		r.read(r.review()) // deleted?
		mock.InOrder(r.missing(l), r.create(tomb, nil), r.move(l, model.Ending, true, model.Made, model.Started))
		r.sendsBack(l, 1, "h1")
		r.sweep(l)
		done := copyOf(l)
		done.Phase = model.Done
		mock.InOrder(r.current(at("h1")), r.create(late, errTaken), r.runRead(tomb), r.byRun(done))
	}
	_, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.ErrorIs(r.t, err, repair.ErrEnded)
	assert.Equal(r.t, tomb.ID, late.ID, "the late creator finds the id taken")
	return tomb, late
}

// The reservation timed out while its creator was still building the run: the creator's
// insert finds the reservation over, so no runner waits for it.
func TestDrop_LateCreatorCancelsItsRun(t *testing.T) {
	r := newRig(t)
	tomb, _ := r.sweptDuringBuild()
	assert.NotEqual(t, runmodel.RunQueued, tomb.State)
	assert.Zero(t, r.watched)
}

// A reservation ended with no run: a creator that inserts late finds the id taken by a
// terminal run, so no live run is left that nobody owns.
func TestDrop_TombstoneStopsALateInsert(t *testing.T) {
	r := newRig(t)
	tomb, _ := r.sweptDuringBuild()
	assert.Equal(t, runmodel.RunFailed, tomb.State)
	assert.False(t, tomb.Live)
}

// The sweep finds no run past the deadline, and the late creator inserts and a runner leases
// it before the sweep takes the id: the sweep finds the creator's run and watches it, it
// does not end a lane whose run a runner holds.
func TestEnd_ALateCreatorKeepsTheLaneWhileLeased(t *testing.T) {
	r := newRig(t)
	l := r.unbuilt()
	r.now = r.now.Add(model.Timeout)
	r.read(r.review()) // deleted?
	mock.InOrder(r.missing(l), r.create(&runmodel.Run{}, errTaken), r.runRead(r.stored(l, runmodel.RunPreparing)))
	r.sweep(l) // no cancel, no move and no hand-over is expected: the lease wins
	assert.Equal(t, 1, r.watched)
}

// A run that could not be built by its deadline: the reservation was made, so it ends
// like a run (its run of the day stays used: a build that keeps failing uses the quota up,
// then a session takes over), and it is handed over once.
func TestDrop_NoRunByTheDeadline(t *testing.T) {
	r := newRig(t)
	l := r.unbuilt()
	r.now = r.now.Add(model.Timeout)
	r.read(r.review()) // deleted?
	mock.InOrder(r.missing(l), r.create(&runmodel.Run{}, nil), r.move(l, model.Ending, true, model.Made, model.Started))
	r.sendsBack(l, 1, "h1")
	r.sweep(l) // no Drop: the run of the day stays used
}

// A task deleted while its run waits: the sweep cancels the queued run.
func TestRecover_DeletedTask(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	gone := func() *mock.Call {
		return r.tasks.EXPECT().FindByID(ofAlice, r.task).Return(nil, task.ErrTaskNotFound).Once()
	}
	gone() // the deleted check
	r.cancels(l)
	r.move(l, model.Ending, true, model.Made, model.Started)
	mock.InOrder(r.attempt(l, 1, false, gone()), r.finish(l, 1, "", true))
	r.sweep(l)
}

// A runner leases the queued run between the read and the cancel: the cancel matches
// nothing, the run is watched and the lane does not end.
func TestTimeout_ALeaseBeforeTheCancel(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.now = r.now.Add(model.Timeout)
	r.read(r.review()) // deleted?
	mock.InOrder(
		r.runRead(r.stored(l, runmodel.RunQueued)),
		r.cancel(l, false),
		r.runRead(r.stored(l, runmodel.RunPreparing)),
	)
	r.sweep(l) // no move and no hand-over is expected
	assert.Equal(t, 1, r.watched)
}
