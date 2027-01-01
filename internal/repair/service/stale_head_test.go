package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
	runmodel "iamhero.dev/internal/runner/model"
)

// leaves is a won reservation of h1 that finds h2: it makes no run, gives its run of the
// day back and has h2 judged.
func (r *rig) leaves(l *model.Lane) {
	r.read(r.review()) // deleted?
	r.current(at("h2"))
	r.drops(l, true)
	r.judges(l, 1, "h2", nil)
}

// tombstones is an insert that finds h2: the id gets a terminal run and h2 is judged.
func (r *rig) tombstones(l *model.Lane) *runmodel.Run {
	tomb := &runmodel.Run{}
	r.current(at("h2"))
	r.create(tomb, nil)
	r.again(l, tomb)
	r.move(l, model.Ending, true, model.Made, model.Started)
	r.judges(l, 1, "h2", nil)
	return tomb
}

// h2 comes after the look read h1 and before it wins the lane: no run, the run of the day
// goes back, and h2 is judged.
func TestStaleHead_APushDuringTheBudget(t *testing.T) {
	r := newRig(t)
	l := &model.Lane{}
	r.free(nil, "h1")
	r.mayRun(nil)
	r.reserve(l, true)
	r.leaves(l)
	_, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.ErrorIs(t, err, repair.ErrEnded)
}

// A stalls in the budget while B repairs h1, h2 comes and its judgement fails. A wins the
// lane, which clears the waiting h2: h1 gets no second run and h2 is judged all the same.
func TestStaleHead_AWaitingLookIsNotLost(t *testing.T) {
	r := newRig(t)
	r.free(nil, "h1")
	r.mayRun(nil).Run(then(func() {
		b, _ := r.admits()
		r.failsToLook(b, "h2")
		a := &model.Lane{}
		r.reserve(a, true)
		r.leaves(a)
	}))
	_, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.ErrorIs(t, err, repair.ErrEnded)
}

// A crash after the reservation of h1, then the push of h2, then the sweep.
func TestStaleHead_BeforeRecovery(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Reserved)
	r.leaves(l)
	r.sweep(l)
}

// The run of h1 could not be built and h2 comes: the sweep does not insert it. A made run
// stays counted.
func TestStaleHead_MadeWithoutARun(t *testing.T) {
	r := newRig(t)
	l := r.unbuilt()
	r.buildErr = nil
	r.read(r.review()) // deleted?
	r.missing(l)
	tomb := r.tombstones(l)
	r.sweep(copyOf(l))
	assert.False(t, tomb.Live, "the one run is the terminal one that keeps the id")
	assert.Zero(t, r.watched)
}

// The head cannot be read after the lane was won: nothing ends, and the next sweep makes
// the run.
func TestStaleHead_UnreadableIsUnsure(t *testing.T) {
	r := newRig(t)
	l := &model.Lane{}
	r.free(nil, "h1")
	r.mayRun(nil)
	r.reserve(l, true)
	r.read(r.review()) // deleted?
	r.prs.EXPECT().Current(anyCtx, mockPR(r)).Return(nil, assert.AnError).Once()
	_, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.ErrorIs(t, err, assert.AnError)
	run := &runmodel.Run{}
	r.makes(l, "h1")
	r.inserts(l, run, "h1")
	r.sweep(copyOf(l))
	assert.Equal(t, model.Made, l.Phase)
	assert.Equal(t, l.RunID, run.ID)
}

// h2 comes while the run of h1 is built: it is not queued.
func TestStaleHead_APushDuringTheBuild(t *testing.T) {
	r := newRig(t)
	l := &model.Lane{}
	r.free(nil, "h1")
	r.mayRun(nil)
	r.reserve(l, true)
	r.makes(l, "h1")
	r.missing(l)
	var tomb *runmodel.Run
	r.build = func() { tomb = r.tombstones(l) }
	_, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.ErrorIs(t, err, repair.ErrEnded)
	assert.Equal(t, runmodel.RunFailed, tomb.State)
	assert.Zero(t, r.watched)
}

// The reservation of h1 is dropped because h2 came, and before its hand-over a force push
// brings h1 back: nothing was tried for h1, so it is judged again and not sent back. The
// same after a crash between the decision on the task and the end of the lane.
func TestStaleHead_TheOldHeadComesBack(t *testing.T) {
	for name, crash := range map[string]bool{"at once": false, "after a crash": true} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			l := r.lane(model.Reserved)
			r.read(r.review()) // deleted?
			r.current(at("h2"))
			r.drops(l, true)
			if !crash {
				r.judges(l, 1, "h1", nil)
				r.sweep(l)
			} else {
				r.handOver(l, 1, "h1", r.read(r.review()), r.current(at("h1"))).Run(then(func() { panic("crash") }))
				r.unsettled(l)
				require.Panics(t, func() { _ = r.svc.Recover(r.ctx) })
				r.now = r.now.Add(2 * time.Minute)
				ending := copyOf(l)
				ending.Phase, ending.Left = model.Ending, true
				r.judged(r.afterTheDecision(ending, 2, "h1", "h1"), ending, "h1", nil)
				r.sweep(ending)
			}
			next, _ := r.admitsAt(r.lane(model.Done), "h1")
			_, err := r.svc.Admit(r.ctx, r.ask("h1"))
			require.NoError(t, err)
			assert.False(t, next.Left, "a new run starts without the mark")
			r.ends(next, "h1") // its end sends h1 back as ever
		})
	}
}

// The head leaves at the insert and is back before the hand-over, also after a crash: nothing
// was tried for h1, so it is judged again and not sent back.
func TestStaleHead_TheHeadLeftAtInsertAndCameBack(t *testing.T) {
	for name, crash := range map[string]bool{"at once": false, "after a crash": true} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			l := r.lane(model.Made)
			tomb := &runmodel.Run{}
			r.read(r.review()) // deleted?
			r.missing(l)
			r.current(at("h2"))
			r.create(tomb, nil)
			if crash {
				r.lanes.EXPECT().ByRun(anyCtx, alice, l.RunID).Run(func(context.Context, string, bson.ObjectID) { panic("crash") }).Return(nil, nil).Once()
				r.unsettled(l)
				require.Panics(t, func() { _ = r.svc.Recover(r.ctx) })
				r.read(r.review()) // deleted?
				r.runRead(tomb)
			} else {
				r.again(l, tomb)
			}
			r.move(l, model.Ending, true, model.Made, model.Started)
			r.judges(l, 1, "h1", nil)
			r.sweep(copyOf(l))
			require.NotNil(t, tomb.Repair)
			assert.True(t, tomb.Repair.Left)
		})
	}
}

// Two creators: this one sees h2 after the other one inserted the run of h1. That run is
// cancelled as left, so no runner gets it and it is not watched.
func TestStaleHead_AnotherCreatorInsertedFirst(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	queued := r.stored(l, runmodel.RunQueued)
	cancelled := r.stored(l, runmodel.RunFailed)
	cancelled.Repair.Left = true
	r.read(r.review()) // deleted?
	r.missing(l)
	r.current(at("h2"))
	r.create(&runmodel.Run{}, assert.AnError)
	r.runRead(queued)
	r.cancelsAsLeft(l)
	r.runRead(cancelled)
	r.again(l, cancelled)
	r.move(l, model.Ending, true, model.Made, model.Started)
	r.judges(l, 1, "h2", nil)
	r.sweep(copyOf(l))
	assert.Zero(t, r.watched)
}
