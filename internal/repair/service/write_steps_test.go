package service_test

import (
	"context"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/repair/model"
	runmodel "iamhero.dev/internal/runner/model"
)

// refuse is the write that wins a free lane for the hand-over of a head without a run.
func (r *rig) refuse(l *model.Lane, won bool, during ...func()) *mock.Call {
	return r.lanes.EXPECT().Refuse(anyCtx, r.won(model.Ending)).
		Run(func(_ context.Context, x *model.Lane) { taken(l, x, during) }).Return(won, nil).Once()
}

func (r *rig) refuseUsedUp(l *model.Lane, won bool) *mock.Call {
	return r.lanes.EXPECT().RefuseUsedUp(anyCtx, r.won(model.Ending)).
		Run(func(_ context.Context, x *model.Lane) { *l = *x }).Return(won, nil).Once()
}

// drops is the drop of a reservation and of its registration; left: the pull request
// left the head.
func (r *rig) drops(l *model.Lane, left bool) {
	dropped := mock.MatchedBy(func(x *model.Lane) bool { return x.RunID == l.RunID && x.Left == left })
	id := mock.MatchedBy(func(id bson.ObjectID) bool { return id == l.RunID })
	mock.InOrder(
		r.lanes.EXPECT().Drop(anyCtx, dropped).Return(true, nil).Once(),
		r.own.EXPECT().DropRun(ofAlice, id).Return(nil).Once(),
	)
}

// cancel is the conditional write that fails a run nobody took by its deadline.
func (r *rig) cancel(l *model.Lane, ok bool) *mock.Call {
	set := mock.MatchedBy(func(set bson.D) bool {
		return len(set) == 3 && set[0] == bson.E{Key: "state", Value: runmodel.RunFailed} &&
			set[1] == bson.E{Key: "reason", Value: "the conflict repair did not start in time"} && set[2] == bson.E{Key: "updatedAt", Value: r.now}
	})
	return r.runs.EXPECT().SetIfQueued(anyCtx, alice, l.RunID, set).Return(ok, nil).Once()
}

// cancelsAsLeft is the cancel of a queued run whose head is gone.
func (r *rig) cancelsAsLeft(l *model.Lane) *mock.Call {
	set := mock.MatchedBy(func(set bson.D) bool {
		return len(set) == 4 && set[0] == bson.E{Key: "state", Value: runmodel.RunFailed} && set[3] == bson.E{Key: "repair.left", Value: true}
	})
	return r.runs.EXPECT().SetIfQueued(anyCtx, alice, l.RunID, set).Return(true, nil).Once()
}

// cancels is the timeout of a queued run: the cancel, and the read of what the run is then.
func (r *rig) cancels(l *model.Lane) {
	mock.InOrder(r.runRead(r.stored(l, runmodel.RunQueued)), r.cancel(l, true), r.runRead(r.stored(l, runmodel.RunFailed)))
}

// exec is the write that lets machine, at epoch, execute the run of l.
func (r *rig) exec(l *model.Lane, holder bson.ObjectID, epoch int64, ok bool) *mock.Call {
	return r.runs.EXPECT().AuthorizeExec(anyCtx, alice, l.RunID, holder, epoch, r.now).Return(ok, nil).Once()
}

func (r *rig) start(l *model.Lane, ok bool) *mock.Call {
	return r.tasks.EXPECT().StartRepair(ofAlice, r.task, l.RunID, r.now).Return(ok, nil).Once()
}

// authorizes is one ask of the runner of l's run: the run, the lane, then the grant, in
// that order. ok is the answer of the last write.
func (r *rig) authorizes(l *model.Lane, epoch int64, ok bool) {
	calls := []*mock.Call{r.byRun(l), r.exec(l, machine, epoch, true)}
	if l.Phase != model.Started {
		calls = append(calls, r.move(l, model.Started, true, model.Made))
	}
	mock.InOrder(append(calls, r.start(l, ok))...)
}

// endRepair is the one write of a result under the lease of machine at epoch.
func (r *rig) endRepair(l *model.Lane, epoch int64, result, reason string, wrote bool) *mock.Call {
	return r.runs.EXPECT().EndRepair(anyCtx, alice, l.RunID, machine, epoch, result, reason, r.now).Return(wrote, nil).Once()
}

// ran is the run of l with the result and reason that were stored under machine at epoch.
func (r *rig) ran(l *model.Lane, epoch int64, result, reason string) *runmodel.Run {
	run := r.stored(l, runmodel.RunFailed)
	run.Repair.Result, run.Reason, run.RunnerID, run.LeaseEpoch = result, reason, &machine, epoch
	return run
}
