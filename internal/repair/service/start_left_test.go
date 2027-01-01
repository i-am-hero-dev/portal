package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/repair/model"
	"iamhero.dev/internal/repair/service"
	runmodel "iamhero.dev/internal/runner/model"
)

// h2 comes after the run was queued: the start is refused without a write of the run or the
// grant, and h1, should it be back by the hand-over, is judged again. An unreadable head
// refuses and allows nothing.
func TestStart_AHeadThatLeftIsRefused(t *testing.T) {
	const reason = "the conflict repair may not start: the pull request left its head"
	r := newRig(t)
	l := r.lane(model.Made)
	r.runRead(r.stored(l, runmodel.RunPreparing))
	r.byRun(l)
	r.prs.EXPECT().Current(anyCtx, mockPR(r)).Return(nil, assert.AnError).Once()
	_, err := r.svc.Start(r.ctx, alice, r.run, machine, 1)
	require.ErrorIs(t, err, assert.AnError)

	r.runRead(r.stored(l, runmodel.RunPreparing))
	r.byRun(l)
	r.current(at("h2"))
	r.move(l, model.Made, true, model.Made)
	r.endRepair(l, 1, runmodel.RepairRefused, reason, true)
	r.runRead(r.ran(l, 1, runmodel.RepairRefused, reason))
	left := copyOf(l)
	left.Left = true
	r.byRun(left)
	r.read(r.review()) // deleted?
	r.runRead(r.ran(l, 1, runmodel.RepairRefused, reason))
	r.move(left, model.Ending, true, model.Made, model.Started)
	r.judges(left, 1, "h1", nil)
	r.asks(1, service.AnswerRefused)
}

// The agent was allowed to start and h2 comes: a late copy of the ask reads no head and
// finds the start. Nor does an ask of an older lease mark the lane.
func TestStart_ALateAskLeavesAStartedRunAlone(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Started)
	r.runRead(leased(r.stored(l, runmodel.RunPreparing), machine, 2))
	r.byRun(l)
	r.byRun(l)
	r.exec(l, machine, 2, true)
	r.start(l, true)
	r.asks(2, service.AnswerOK) // no read of the pull request
	made := r.lane(model.Made)
	r.stale(made, leased(r.stored(made, runmodel.RunPreparing), machine, 2), 1)
	r.asks(1, service.AnswerStale) // no read, no write of the lane
}

// The sweep read the lane before a start marked it left: the lease of the hand-over tells it,
// so h1, which is back, is judged again and not sent back.
func TestStart_AnOldCopyOfTheLaneStillLearnsLeft(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.read(r.review())                                     // deleted?
	r.runRead(r.ran(l, 1, runmodel.RepairRefused, "gone")) // the refusal carries no mark
	r.move(l, model.Ending, true, model.Made, model.Started)
	lease := r.lanes.EXPECT().TakeHandoff(anyCtx, of(l), r.now, r.now.Add(time.Minute)).
		Run(func(_ context.Context, x *model.Lane, _, _ time.Time) { x.HandoffTry, x.Left = 1, true }).Return(true, nil).Once()
	finish := r.finish(l, 1, "h1", true)
	mock.InOrder(lease, r.handOff(l, 1, true), r.read(r.review()), r.current(at("h1")), r.decide(l, 1, true), finish)
	r.judged(finish, l, "h1", nil)
	r.sweep(copyOf(l))
}

// Another try marks the lane left after this one judged h1 and before it moves the lane: the
// start is refused for the head, and the hand-over judges the head of then.
func TestStart_MarkedLeftBeforeItsStartIsRefused(t *testing.T) {
	const reason = "the conflict repair may not start: the pull request left its head"
	r := newRig(t)
	l := r.lane(model.Made)
	left := copyOf(l)
	left.Left = true
	r.runRead(r.stored(l, runmodel.RunPreparing))
	r.byRun(l)
	r.current(at("h1"))
	r.byRun(left)
	r.exec(left, machine, 1, true)
	r.move(left, model.Started, false, model.Made)
	r.byRun(left)
	r.endRepair(l, 1, runmodel.RepairRefused, reason, true)
	r.runRead(r.ran(l, 1, runmodel.RepairRefused, reason))
	r.byRun(left)
	r.read(r.review()) // deleted?
	r.runRead(r.ran(l, 1, runmodel.RepairRefused, reason))
	r.move(left, model.Ending, true, model.Made, model.Started)
	r.judges(left, 1, "h1", nil)
	r.asks(1, service.AnswerRefused)
}

// The start comes first: the mark is refused, nothing is ended and the next ask finds the start.
func TestStart_AMarkAfterTheStartIsRefused(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.runRead(r.stored(l, runmodel.RunPreparing))
	r.byRun(l)
	r.current(at("h2"))
	r.move(l, model.Made, false, model.Made)
	_, err := r.svc.Start(r.ctx, alice, r.run, machine, 1)
	require.ErrorContains(t, err, "the repair lane moved")

	started := copyOf(l)
	started.Phase = model.Started
	r.runRead(r.stored(l, runmodel.RunPreparing))
	r.byRun(started)
	r.byRun(started)
	r.exec(started, machine, 1, true)
	r.start(started, true)
	r.asks(1, service.AnswerOK)
}
