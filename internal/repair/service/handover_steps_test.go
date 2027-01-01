package service_test

import (
	"context"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
	runmodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// over is a look at a made or started lane whose run is over: the lane moves to ending.
// The watch reads the lane first (byRun or unsettled), then this.
func (r *rig) over(l *model.Lane) *mock.Call {
	if l.Phase == model.Made {
		r.read(r.review()) // deleted?
	}
	r.runRead(r.stored(l, runmodel.RunCleaned))
	return r.move(l, model.Ending, true, model.Made, model.Started)
}

// lease is one try to lease the hand-over now; a won one gets the number try.
func (r *rig) lease(l *model.Lane, try int64, won bool) *mock.Call {
	return r.lanes.EXPECT().TakeHandoff(anyCtx, of(l), r.now, r.now.Add(time.Minute)).
		Run(func(_ context.Context, x *model.Lane, _, _ time.Time) {
			if won {
				x.HandoffTry = try
			}
		}).Return(won, nil).Once()
}

func (r *rig) handOff(l *model.Lane, try int64, ok bool) *mock.Call {
	h := mock.MatchedBy(func(h taskmodel.RepairHandoff) bool { return h.RunID == l.RunID && h.Try == try })
	return r.tasks.EXPECT().HandOffRepair(ofAlice, r.task, h).Return(ok, nil).Once()
}

// attempt is one try of a hand-over up to where it gets: the lease, the take of the task
// (taken: its answer), then the guard's calls, all in that order. It returns the last one.
func (r *rig) attempt(l *model.Lane, try int64, taken bool, guard ...*mock.Call) *mock.Call {
	calls := append([]*mock.Call{r.lease(l, try, true), r.handOff(l, try, taken)}, guard...)
	mock.InOrder(calls...)
	return calls[len(calls)-1]
}

// handOver is a whole try: the attempt, the decision on the task and the end of the lane
// with look, one chain. It returns the finish.
func (r *rig) handOver(l *model.Lane, try int64, look string, guard ...*mock.Call) *mock.Call {
	finish := r.finish(l, try, look, true)
	mock.InOrder(r.attempt(l, try, true, guard...), r.decide(l, try, true), finish)
	return finish
}

// sendBack is one send-back of head by the try; why is what it says.
func (r *rig) sendBack(l *model.Lane, try int64, head string, why *error, err error) *mock.Call {
	pr := mock.MatchedBy(func(pr repair.PR) bool {
		return pr.Head == head && pr.TaskID == r.task && pr.Handoff == taskmodel.RepairHandoff{RunID: l.RunID, Try: try}
	})
	return r.prs.EXPECT().SendBack(anyCtx, pr, mock.Anything).Run(func(_ context.Context, _ repair.PR, w error) {
		if why != nil {
			*why = w
		}
	}).Return(err).Once()
}

func (r *rig) decide(l *model.Lane, try int64, ok bool) *mock.Call {
	h := mock.MatchedBy(func(h taskmodel.RepairHandoff) bool { return h.RunID == l.RunID && h.Try == try })
	return r.tasks.EXPECT().DecideRepair(ofAlice, r.task, h).Return(ok, nil).Once()
}

// finish is the write of the try that ends the lane with look as the head still to judge.
func (r *rig) finish(l *model.Lane, try int64, look string, ok bool) *mock.Call {
	mine := mock.MatchedBy(func(x *model.Lane) bool { return x.RunID == l.RunID && x.PR == l.PR && x.HandoffTry == try })
	return r.lanes.EXPECT().Finish(anyCtx, mine, look).Return(ok, nil).Once()
}

// look is one judgement of head.
func (r *rig) look(head string, err error) *mock.Call {
	pr := mock.MatchedBy(func(pr repair.PR) bool { return pr.Head == head && pr.Number == 7 })
	return r.prs.EXPECT().Look(anyCtx, pr).Return(err).Once()
}

// looked is the clearing of head, judged for the run of l.
func (r *rig) looked(l *model.Lane, head string) *mock.Call {
	judged := mock.MatchedBy(func(x *model.Lane) bool { return x.RunID == l.RunID && x.PR == l.PR && x.Look == head })
	return r.lanes.EXPECT().Looked(anyCtx, judged).Return(nil).Once()
}

// judged is the judgement of head after the finish, and its clearing when it went through.
func (r *rig) judged(finish *mock.Call, l *model.Lane, head string, err error) {
	calls := []*mock.Call{finish, r.look(head, err)}
	if err == nil {
		calls = append(calls, r.looked(l, head))
	}
	mock.InOrder(calls...)
}

// ended is the report that the run of l is over, up to the lane that is ending.
func (r *rig) ended(l *model.Lane) {
	r.byRun(l)
	r.over(copyOf(l))
}

// sendsBack is a whole hand-over of an ending lane that sends its head back.
func (r *rig) sendsBack(l *model.Lane, try int64, head string) {
	r.handOver(l, try, "", r.read(r.review()), r.current(at(head)), r.sendBack(l, try, head, nil, nil))
}

// silent is a whole hand-over that finds the task as task and so sends nothing back.
func (r *rig) silent(l *model.Lane, try int64, task *taskmodel.Task) {
	r.handOver(l, try, "", r.read(task))
}

// judges is a whole hand-over that sends nothing back and has head judged, with the
// answer err of that judgement.
func (r *rig) judges(l *model.Lane, try int64, head string, err error) {
	r.judged(r.handOver(l, try, head, r.read(r.review()), r.current(at(head))), l, head, err)
}

// foundDecided is the rest of a try that could not take the task, after the take: the
// hand-over was decided, the pull request is at head and the try writes look.
func (r *rig) foundDecided(take *mock.Call, l *model.Lane, try int64, head, look string, ok bool) *mock.Call {
	decided := r.review()
	decided.Repair = &taskmodel.Repair{Over: []bson.ObjectID{l.RunID}}
	finish := r.finish(l, try, look, ok)
	mock.InOrder(take, r.read(decided), r.current(at(head)), finish)
	return finish
}

// afterTheDecision is a whole try of a hand-over that was decided already: the task is
// not taken again and the lane is finished with look.
func (r *rig) afterTheDecision(l *model.Lane, try int64, head, look string) *mock.Call {
	return r.foundDecided(r.attempt(l, try, false), l, try, head, look, true)
}
