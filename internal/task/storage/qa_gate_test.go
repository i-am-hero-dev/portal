//go:build integration

package storage_test

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/faults"
)

func (s *TaskStorageSuite) TestQAGate_ARoundMarksItsEpicOnce() {
	ctx, svc := tenantCtx(gateTenant), s.gate(1)
	for _, status := range []string{model.StatusDone, model.StatusTodo} {
		before := s.epic(ctx, status, nil)
		first, second := bson.NewObjectID(), bson.NewObjectID()
		s.atOnce(ctx, svc, before.ID, first, first)
		s.atOnce(ctx, svc, before.ID, first)
		got := s.gateRead(ctx, before.ID)
		s.Equal([]model.QAMark{{Round: first}}, got.QAMarks)
		s.Equal(before.Rev+1, got.Rev)
		s.ErrorIs(s.saveDone(ctx, before), task.ErrTaskChanged, "decided before the mark")
		s.atOnce(ctx, svc, before.ID, second, second)
		got = s.gateRead(ctx, before.ID)
		s.Equal([]model.QAMark{{Round: first}, {Round: second}}, got.QAMarks)
		if status == model.StatusTodo {
			s.Equal(status, got.Status)
			s.Empty(got.StatusHistory)
			continue
		}
		s.Equal(model.StatusInProgress, got.Status)
		s.Require().Len(got.StatusHistory, 1)
		s.Equal(service.ReasonQAFindings, got.StatusHistory[0].Reason)
	}
}

func (s *TaskStorageSuite) TestQAGate_AConfirmedRoundDoesNotMoveTheEpic() {
	ctx, svc := tenantCtx(gateTenant), s.gate(1)
	epic := s.epic(ctx, model.StatusTodo, nil)
	marked, never := bson.NewObjectID(), bson.NewObjectID()
	stale := s.gateRead(ctx, epic.ID)
	_, err := svc.MarkQARound(ctx, epic.ID, marked, always)
	s.Require().NoError(err)

	stale.ConfirmQARounds(marked, never)
	s.Require().ErrorIs(s.saveDone(ctx, stale), task.ErrTaskChanged)
	got := s.gateRead(ctx, epic.ID)
	s.Empty(got.QAConfirmed)
	s.Equal(model.StatusTodo, got.Status)

	got.ConfirmQARounds(marked, never, marked)
	s.Require().NoError(s.saveDone(ctx, got))
	closed := s.gateRead(ctx, epic.ID)
	for _, round := range []bson.ObjectID{marked, never} {
		after, err := svc.MarkQARound(ctx, epic.ID, round, always)
		s.Require().NoError(err)
		s.Equal(model.StatusDone, after.Status)
	}
	replayed := s.gateRead(ctx, epic.ID)
	s.Equal(closed.Rev, replayed.Rev)
	s.Equal(closed.QAMarks, replayed.QAMarks)
	s.Equal(closed.QAConfirmed, replayed.QAConfirmed)
	s.ElementsMatch([]bson.ObjectID{marked, never}, replayed.QAConfirmed)

	after, err := svc.MarkQARound(ctx, epic.ID, bson.NewObjectID(), always)
	s.Require().NoError(err)
	s.Equal(model.StatusInProgress, after.Status)
}

func (s *TaskStorageSuite) TestQAGate_TwoRoundsAtOnceMoveTheEpicOnce() {
	ctx, svc := tenantCtx(gateTenant), s.gate(1)
	for status, moves := range map[string]int{model.StatusDone: 1, model.StatusTodo: 0} {
		before := s.epic(ctx, status, nil)
		one, other := bson.NewObjectID(), bson.NewObjectID()
		s.atOnce(ctx, svc, before.ID, one, other)
		got := s.gateRead(ctx, before.ID)
		s.ElementsMatch([]model.QAMark{{Round: one}, {Round: other}}, got.QAMarks)
		s.Equal(before.Rev+2, got.Rev)
		s.Len(got.StatusHistory, moves)
	}
}

// A sibling's close completes the parent again between its reopen and the epic's write.
func (s *TaskStorageSuite) TestQAGate_AParentClosedBeforeTheMoveIsReopened() {
	ctx := tenantCtx(gateTenant)
	parent := s.epic(ctx, model.StatusDone, nil)
	child := s.epic(ctx, model.StatusDone, &parent.ID)
	db := faults.NewMongo(s.T(), dockermongo.SharedURI(s.T()), s.ses.Collection("tasks").Database().Name())
	db.After("tasks", 1, func() { s.Require().NoError(s.saveDone(ctx, s.gateRead(ctx, parent.ID))) })

	_, err := s.gateOn(storage.NewMongoStorage(db.Session(), zap.NewNop()), 3).MarkQARound(ctx, child.ID, bson.NewObjectID(), always)
	s.Require().NoError(err)
	over := s.gateRead(ctx, parent.ID)
	s.Equal(model.StatusInProgress, over.Status)
	s.Equal(parent.Rev+3, over.Rev, "a reopen, the close, a reopen")
	s.Len(over.StatusHistory, 2)
}

// A stop after the parent leaves the epic to the repeat; a repeat after the move touches nothing.
func (s *TaskStorageSuite) TestQAGate_ADoneParentIsReopened() {
	ctx := tenantCtx(gateTenant)
	parent := s.epic(ctx, model.StatusDone, nil)
	child := s.epic(ctx, model.StatusDone, &parent.ID)
	round := bson.NewObjectID()
	db := faults.NewMongo(s.T(), dockermongo.SharedURI(s.T()), s.ses.Collection("tasks").Database().Name())
	stopped, stop := context.WithCancel(ctx)
	db.After("tasks", 1, stop)

	_, err := s.gateOn(storage.NewMongoStorage(db.Session(), zap.NewNop()), 1).MarkQARound(stopped, child.ID, round, always)
	s.Require().ErrorIs(err, context.Canceled)
	over := s.gateRead(ctx, parent.ID)
	s.Equal(model.StatusInProgress, over.Status)
	s.Equal(parent.Rev+1, over.Rev)
	s.Len(over.StatusHistory, 1)
	s.Equal(model.StatusDone, s.gateRead(ctx, child.ID).Status)

	svc := s.gate(1)
	_, err = svc.MarkQARound(ctx, child.ID, round, always)
	s.Require().NoError(err)
	s.Equal(model.StatusInProgress, s.gateRead(ctx, child.ID).Status)

	s.Require().NoError(s.saveDone(ctx, s.gateRead(ctx, parent.ID))) // a person closes over the open epic
	_, err = svc.MarkQARound(ctx, child.ID, round, always)
	s.Require().NoError(err)
	s.Equal(model.StatusDone, s.gateRead(ctx, parent.ID).Status)
}

// An old copy that is saved as it is brings no mark: the round still marks and moves the epic.
func (s *TaskStorageSuite) TestQAGate_ASaveKeepsTheMarks() {
	ctx, svc := tenantCtx(gateTenant), s.gate(1)
	epic := s.epic(ctx, model.StatusDone, nil)
	old, round := s.gateRead(ctx, epic.ID), bson.NewObjectID()
	old.QAMarks = []model.QAMark{{Round: round}}
	old.PendingQAMark = &model.QAMark{Round: round}
	s.Require().NoError(s.store.Update(ctx, old))
	s.Empty(s.gateRead(ctx, epic.ID).QAMarks)

	after, err := svc.MarkQARound(ctx, epic.ID, round, always)
	s.Require().NoError(err)
	s.Equal(model.StatusInProgress, after.Status)
	s.Equal([]model.QAMark{{Round: round}}, after.QAMarks)

	old.QAMarks, old.PendingQAMark = []model.QAMark{{Round: bson.NewObjectID()}}, nil
	s.Require().ErrorIs(s.store.Update(ctx, old), task.ErrTaskChanged, "as long a list, of other rounds")
	got := s.gateRead(ctx, epic.ID)
	s.Equal([]model.QAMark{{Round: round}}, got.QAMarks)
	s.Equal(model.StatusInProgress, got.Status)
	s.Len(got.StatusHistory, 1)
}

// A copy from before a move is not saved over it: of the epic, also one that knows the mark,
// of a parent that a child's round reopened, and of an epic from before its confirmed close.
func (s *TaskStorageSuite) TestQAGate_ALateSaveKeepsTheReopen() {
	ctx, svc := tenantCtx(gateTenant), s.gate(2)
	parent := s.epic(ctx, model.StatusDone, nil)
	epic, round := s.epic(ctx, model.StatusDone, &parent.ID), bson.NewObjectID()
	old, oldParent := s.gateRead(ctx, epic.ID), s.gateRead(ctx, parent.ID)
	_, err := svc.MarkQARound(ctx, epic.ID, round, always)
	s.Require().NoError(err)
	old.QAMarks = []model.QAMark{{Round: round}} // it knows the mark, not the move

	for _, stale := range []*model.Task{old, oldParent} {
		s.Require().ErrorIs(s.store.Update(ctx, stale), task.ErrTaskChanged)
		_, err = svc.MarkQARound(ctx, epic.ID, round, always)
		s.Require().NoError(err)
		got := s.gateRead(ctx, stale.ID)
		s.Equal(model.StatusInProgress, got.Status)
		s.Require().Len(got.StatusHistory, 1)
		s.Equal("system", got.StatusHistory[0].ChangedBy)
	}
	s.Equal([]model.QAMark{{Round: round}}, s.gateRead(ctx, epic.ID).QAMarks)

	open := s.gateRead(ctx, epic.ID)
	closing := s.gateRead(ctx, epic.ID)
	closing.ConfirmQARounds(round)
	s.Require().NoError(s.saveDone(ctx, closing))
	s.Require().ErrorIs(s.store.Update(ctx, open), task.ErrTaskChanged)
	_, err = svc.MarkQARound(ctx, epic.ID, round, always)
	s.Require().NoError(err)
	got := s.gateRead(ctx, epic.ID)
	s.Equal(model.StatusDone, got.Status)
	s.Equal(closing.Rev, got.Rev)
	s.Len(got.StatusHistory, 1)
	s.Equal([]bson.ObjectID{round}, got.QAConfirmed)
}

func (s *TaskStorageSuite) TestQAGate_OnlyAGuardedCloseConfirms() {
	ctx, svc := tenantCtx(gateTenant), s.gate(1)
	epic, round := s.epic(ctx, model.StatusDone, nil), bson.NewObjectID()
	old := s.gateRead(ctx, epic.ID)
	old.ConfirmQARounds(round)
	s.Require().NoError(s.store.Update(ctx, old)) // no revision
	open := s.epic(ctx, model.StatusTodo, nil)
	open.ConfirmQARounds(round)
	rev := open.Rev
	open.PendingRev = &rev
	s.Require().NoError(s.store.Update(ctx, open)) // not a close
	s.Empty(s.gateRead(ctx, epic.ID).QAConfirmed)
	s.Empty(s.gateRead(ctx, open.ID).QAConfirmed)

	after, err := svc.MarkQARound(ctx, epic.ID, round, always)
	s.Require().NoError(err)
	s.Equal(model.StatusInProgress, after.Status)
}

func (s *TaskStorageSuite) TestQAGate_ADeletedEpicIsNotMarked() {
	ctx, svc := tenantCtx(gateTenant), s.gate(0)
	epic := s.epic(ctx, model.StatusDone, nil)
	s.Require().NoError(s.store.SoftDelete(ctx, epic.ID))

	_, err := svc.MarkQARound(ctx, epic.ID, bson.NewObjectID(), always)
	s.ErrorIs(err, task.ErrTaskNotFound)
}
