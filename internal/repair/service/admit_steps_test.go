package service_test

import (
	"context"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
	"iamhero.dev/internal/runner"
	runmodel "iamhero.dev/internal/runner/model"
)

// makes are the writes from a won reservation to a made lane, in their order; it returns
// the last of them.
func (r *rig) makes(l *model.Lane, head string) *mock.Call {
	made := r.move(l, model.Made, true, model.Reserved)
	mock.InOrder(
		r.read(r.review()), // deleted?
		r.current(at(head)),
		r.grant(l, true),
		r.register(l),
		made,
	)
	return made
}

// missing is a read of the run that finds none under the lane's id.
func (r *rig) missing(l *model.Lane) *mock.Call {
	return r.runs.EXPECT().Get(anyCtx, alice, idOf(l)).Return(nil, runner.ErrRunNotFound).Once()
}

// runRead is a read that finds run; run may be filled only by the insert.
func (r *rig) runRead(run *runmodel.Run) *mock.Call {
	id := mock.MatchedBy(func(id bson.ObjectID) bool { return id == run.ID })
	return r.runs.EXPECT().Get(anyCtx, alice, id).Return(run, nil).Once()
}

// create is one insert of a run; what was inserted is put into run.
func (r *rig) create(run *runmodel.Run, err error) *mock.Call {
	return r.runs.EXPECT().Create(anyCtx, mock.AnythingOfType("*model.Run")).
		Run(func(_ context.Context, x *runmodel.Run) { *run = *x; run.Live = runmodel.IsLive(x.State) }).Return(err).Once()
}

// again is the read of a made lane after an insert, and of its run.
func (r *rig) again(l *model.Lane, run *runmodel.Run) {
	mock.InOrder(
		r.lanes.EXPECT().ByRun(anyCtx, alice, idOf(l)).RunAndReturn(func(context.Context, string, bson.ObjectID) (*model.Lane, error) {
			l.Phase = model.Made
			return copyOf(l), nil
		}).Once(),
		r.read(r.review()),
		r.runRead(run),
	)
}

// inserts is the insert of the run of a made lane, and its watch; it returns the insert.
func (r *rig) inserts(l *model.Lane, run *runmodel.Run, head string) *mock.Call {
	create := r.create(run, nil)
	mock.InOrder(r.missing(l), r.current(at(head)), create)
	r.again(l, run)
	return create
}

// admitsAt is a whole look that wins the lane at head and queues its run. before is the
// lane as the look finds it. The run is inserted only once its lane is made.
func (r *rig) admitsAt(before *model.Lane, head string) (*model.Lane, *runmodel.Run) {
	l, run := &model.Lane{}, &runmodel.Run{}
	r.free(before, head)
	r.mayRun(nil)
	r.reserve(l, true)
	made := r.makes(l, head)
	r.inserts(l, run, head).NotBefore(made)
	return l, run
}

// admits is admitsAt h1, done: the look is made and answered with the reserved id.
func (r *rig) admits() (*model.Lane, *runmodel.Run) {
	r.t.Helper()
	l, run := r.admitsAt(nil, "h1")
	id, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.NoError(r.t, err)
	require.Equal(r.t, l.RunID, id)
	return l, run
}

// watches is a look or a sweep at a lane whose run is live in state.
func (r *rig) watches(l *model.Lane, state string) {
	if l.Phase == model.Made {
		r.read(r.review()) // deleted?
	}
	r.runRead(r.stored(l, state))
}

// unsettled is what a sweep finds.
func (r *rig) unsettled(lanes ...*model.Lane) *mock.Call {
	out := make([]model.Lane, len(lanes))
	for i, l := range lanes {
		out[i] = *l
	}
	return r.lanes.EXPECT().Unsettled(anyCtx).Return(out, nil).Once()
}

// sweep runs Recover over these lanes.
func (r *rig) sweep(lanes ...*model.Lane) {
	r.t.Helper()
	r.unsettled(lanes...)
	require.NoError(r.t, r.svc.Recover(context.Background()))
}

// then is a hook of an expectation: what happens while that call is on its way.
func then(f func()) func(mock.Arguments) { return func(mock.Arguments) { f() } }

// idOf matches the run id of a lane that may be filled only by the reservation.
func idOf(l *model.Lane) any {
	return mock.MatchedBy(func(id bson.ObjectID) bool { return id == l.RunID })
}

// mockPR matches a read of a pull request of the task.
func mockPR(r *rig) any {
	return mock.MatchedBy(func(pr repair.PR) bool { return pr.TaskID == r.task })
}
