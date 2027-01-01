package service_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
)

var noConflict = repair.Now{Head: "h1", Approved: true}

// laterTry is a sweep after the lease ran out that finds nothing to send back and ends the
// lane: the ok of h1 is gone for the moment.
func (r *rig) laterTry() {
	r.t.Helper()
	l := r.lane(model.Ending)
	r.now = r.now.Add(2 * time.Minute)
	r.handOver(l, 2, "", r.read(r.review()), r.current(repair.Now{Head: "h1", Conflict: true}))
	r.sweep(l)
}

// A reads h1 without a conflict, decides and stalls before it finishes. h2 is pushed, A's
// lease runs out, and B finds the decision made: it takes nothing, finishes and has h2
// judged. The write of A lands after that and matches nothing, so A judges nothing.
func TestHandoff_AStaleHolderChangesNothing(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.ended(l)
	late := r.finish(l, 1, "", false)
	mock.InOrder(r.attempt(l, 1, true, r.read(r.review()), r.current(noConflict)), r.decide(l, 1, true), late)
	late.Run(then(func() {
		ending := r.lane(model.Ending)
		r.now = r.now.Add(2 * time.Minute)
		r.judged(r.afterTheDecision(ending, 2, "h2", "h2"), ending, "h2", nil)
		r.sweep(ending)
	}))
	require.NoError(t, r.svc.Ended(r.ctx, alice, r.run))
}

// A stale hand-over goes on after its lane was handed over and a later run got the task:
// its send-back does not have the task any more. The fence is the adapter's: the contract of
// repair.PullRequests (internal/repair/iface.go), to be tested with the adapter, which does
// not exist yet. Here the mock refuses; the service must then write nothing.
func TestHandoff_AStaleSendBackIsRefused(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	fenced := errors.New("this hand-over does not have the task")
	r.ended(l)
	r.attempt(l, 1, true, r.read(r.review()), r.current(at("h1")),
		r.sendBack(l, 1, "h1", nil, fenced).Run(then(func() { // A is about to send back
			r.laterTry()
			next, _ := r.admitsAt(r.lane(model.Done), "h1")
			id, err := r.svc.Admit(r.ctx, r.ask("h1"))
			require.NoError(t, err)
			require.Equal(t, next.RunID, id)
			require.NotEqual(t, r.run, id)
		})))
	// A neither decides nor finishes: the later run keeps its grant.
	require.ErrorIs(t, r.svc.Ended(r.ctx, alice, r.run), fenced)
}

// The clearing of h2, judged for one run, comes late: a later run of the pull request left
// h2 to judge again. Each clearing names its own run and head; storage keeps the later one.
func TestLooked_OfAnEarlierRun(t *testing.T) {
	r := newRig(t)
	early := waiting(r.lane(model.Made), "h2")
	later := copyOf(early)
	later.RunID = bson.NewObjectID()
	for _, l := range []*model.Lane{early, later} {
		mock.InOrder(r.look("h2", nil), r.looked(l, "h2"))
		r.sweep(l)
	}
}

// A leased the hand-over and stalls before it takes the task. B decides that nothing is
// sent back and finishes, and the ok comes back. A goes on, or its write comes with no A
// behind it: the task is not taken again, and the next run gets its grant.
func TestHandoff_AStaleTakeAfterTheDecision(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.ended(l)
	take := r.attempt(l, 1, false)
	take.Run(then(func() {
		r.laterTry()
		r.foundDecided(take, l, 1, "h1", "", false)
	}))
	require.NoError(t, r.svc.Ended(r.ctx, alice, r.run)) // nothing is sent back
	next, _ := r.admitsAt(r.lane(model.Done), "h1")
	_, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.NoError(t, err)
	assert.NotEqual(t, r.run, next.RunID)
}

// The same while B still has the task: the earlier try does not take it from the later one.
func TestHandoff_AStaleTakeDuringALaterTry(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.ended(l)
	take := r.attempt(l, 1, false)
	take.Run(then(func() {
		ending := r.lane(model.Ending)
		r.now = r.now.Add(2 * time.Minute)
		r.sendsBack(ending, 2, "h1")
		r.sweep(ending)
		r.foundDecided(take, l, 1, "h1", "", false)
	}))
	require.NoError(t, r.svc.Ended(r.ctx, alice, r.run))
}

// A crash between the decision on the task and the end of the lane, and a push meanwhile:
// nothing is sent back again, the lane ends, and the new head is judged.
func TestHandoff_ACrashAfterTheDecision(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.ended(l)
	r.handOver(l, 1, "", r.read(r.review()), r.current(at("h1")), r.sendBack(l, 1, "h1", nil, nil)).
		Run(then(func() { panic("crash") }))
	require.Panics(t, func() { _ = r.svc.Ended(r.ctx, alice, r.run) })
	r.now = r.now.Add(2 * time.Minute)
	ending := r.lane(model.Ending)
	r.judged(r.afterTheDecision(ending, 2, "h2", "h2"), ending, "h2", nil)
	r.sweep(ending)
}
