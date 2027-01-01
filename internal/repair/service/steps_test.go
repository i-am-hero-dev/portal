package service_test

import (
	"context"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	orchmodel "iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// of matches a write of the lane of l's run. l may still be empty when the expectation is
// made: it is filled by the reservation.
func of(l *model.Lane) any {
	return mock.MatchedBy(func(x *model.Lane) bool { return x.RunID == l.RunID && x.PR == l.PR })
}

func copyOf(l *model.Lane) *model.Lane { c := *l; return &c }

// won matches the lane that a look asks to win: its task, in phase, counted on today.
func (r *rig) won(phase string) any {
	return mock.MatchedBy(func(x *model.Lane) bool {
		return x.TenantID == alice && x.TaskID == r.task && x.ProjectID == project && x.Phase == phase && !x.RunID.IsZero() &&
			x.Day == model.DayOf(r.now) && x.At.Equal(r.now) && x.Deadline.Equal(r.now.Add(model.Timeout))
	})
}

func (r *rig) get(l *model.Lane) *mock.Call {
	if l == nil {
		return r.lanes.EXPECT().Get(anyCtx, alice, "Acme/Shop", 7).Return(nil, repair.ErrNotFound).Once()
	}
	return r.lanes.EXPECT().Get(anyCtx, alice, "Acme/Shop", 7).Return(copyOf(l), nil).Once()
}

func (r *rig) byRun(l *model.Lane) *mock.Call {
	return r.lanes.EXPECT().ByRun(anyCtx, alice, l.RunID).Return(copyOf(l), nil).Once()
}

func (r *rig) owned(owned bool) *mock.Call {
	return r.lanes.EXPECT().OwnedForTask(anyCtx, alice, r.task).Return(owned, nil).Once()
}

func (r *rig) read(t *taskmodel.Task) *mock.Call {
	return r.tasks.EXPECT().FindByID(ofAlice, r.task).Return(t, nil).Once()
}

// current is one read of the pull request.
func (r *rig) current(now repair.Now) *mock.Call {
	pr := mock.MatchedBy(func(pr repair.PR) bool { return pr.TaskID == r.task })
	return r.prs.EXPECT().Current(anyCtx, pr).Return(&now, nil).Once()
}

// free are the reads of a look that finds the pull request and the task free.
func (r *rig) free(lane *model.Lane, head string) {
	r.get(lane)
	r.owned(false)
	r.read(r.review())
	r.current(at(head))
}

func (r *rig) mayRun(err error) *mock.Call {
	return r.budget.EXPECT().MayRun(anyCtx, project).Return(err).Once()
}

// reserve is one reservation; the lane that was asked for is put into l, then during runs:
// what other actors do before the answer is back.
func (r *rig) reserve(l *model.Lane, won bool, during ...func()) *mock.Call {
	return r.lanes.EXPECT().Reserve(anyCtx, r.won(model.Reserved)).
		Run(func(_ context.Context, x *model.Lane) { taken(l, x, during) }).Return(won, nil).Once()
}

func taken(l, x *model.Lane, during []func()) {
	*l = *x
	for _, f := range during {
		f()
	}
}

func (r *rig) grant(l *model.Lane, ok bool) *mock.Call {
	run := mock.MatchedBy(func(id bson.ObjectID) bool { return id == l.RunID })
	return r.tasks.EXPECT().GrantRepair(ofAlice, r.task, run, r.now).Return(ok, nil).Once()
}

func (r *rig) register(l *model.Lane) *mock.Call {
	own := mock.MatchedBy(func(o *orchmodel.Run) bool {
		return assert.ObjectsAreEqual(&orchmodel.Run{ProjectID: project, RunID: l.RunID, Role: orchmodel.RoleExecutor, TaskKey: "DEMO-1", TaskID: r.task, At: l.At}, o)
	})
	return r.own.EXPECT().AddRun(ofAlice, own).Return(nil).Once()
}

func (r *rig) move(l *model.Lane, to string, ok bool, from ...string) *mock.Call {
	return r.lanes.EXPECT().Move(anyCtx, of(l), from, to).Return(ok, nil).Once()
}
