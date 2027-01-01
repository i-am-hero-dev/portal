//go:build integration

package storage_test

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	epicqamodel "iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/utc"
)

// finding stores a round of the epic with one defect that waits for its task.
func (s *TaskStorageSuite) finding(ctx context.Context, epic bson.ObjectID, number int, key string) bson.ObjectID {
	s.T().Helper()
	r := epicqamodel.Round{ID: bson.NewObjectID(), TenantID: gateTenant, EpicID: epic, Number: number, RunID: bson.NewObjectID(),
		Filings: []epicqamodel.Filing{{Key: key, Kind: epicqamodel.KindDefect, State: epicqamodel.FilingPending}}}
	_, err := s.ses.Collection("epic_qa_rounds").InsertOne(ctx, r)
	s.Require().NoError(err)
	return r.ID
}

// confirmed is a close by the page with what it showed, an ordinary or a direct one.
func confirmed(direct bool, shown ...model.QABlocker) *task.UpdateInput {
	done, why := model.StatusDone, "shipped by hand, the review is not needed"
	in := &task.UpdateInput{Status: &done, QAConfirm: shown}
	if direct {
		in.CloseDirect, in.Reason = true, &why
	}
	return in
}

var closes = map[string]struct {
	direct bool
	from   string
}{"normal": {false, model.StatusReview}, "direct": {true, model.StatusTodo}}

func (s *TaskStorageSuite) TestQAConfirm_ClosesOverWhatWasShown() {
	ctx := tenantCtx(gateTenant)
	for name, c := range closes {
		epic := s.epic(ctx, c.from, nil)
		round := s.finding(ctx, epic.ID, 2, "lost-answer")
		svc, announced := s.closer(func() {})

		_, err := svc.Update(ctx, epic.ID.Hex(), confirmed(c.direct))
		var found *task.QAFindingsError
		s.Require().ErrorAs(err, &found, name)
		s.Empty(s.gateRead(ctx, epic.ID).StatusHistory, "%s: no step was made", name)

		start := utc.Now()
		_, err = svc.Update(ctx, epic.ID.Hex(), confirmed(c.direct, found.Blockers...))
		s.T().Logf("%s confirmed close: %s", name, utc.Now().Sub(start))
		s.Require().NoError(err, name)
		stored := s.gateRead(ctx, epic.ID)
		s.Equal(model.StatusDone, stored.Status, name)
		s.True(stored.QAConfirmedOver(round), "%s: its filing must leave the epic done", name)
		s.Contains(*announced, "task.completed", name)
	}
}

// A person saw round 2. Then an older round's task opens again, or round 3 records a defect.
func (s *TaskStorageSuite) TestQAConfirm_WhatWasNotShownRefuses() {
	ctx := tenantCtx(gateTenant)
	shown := model.QABlocker{Round: 2, Key: "lost-answer"}
	for name, c := range closes {
		for _, older := range []bool{true, false} {
			epic := s.epic(ctx, c.from, nil)
			defect := s.epic(ctx, model.StatusDone, &epic.ID)
			s.accept(ctx, epic.ID, &defect.ID) // round 1, key lost-answer: the same key as round 2
			s.finding(ctx, epic.ID, 2, shown.Key)
			if older {
				defect.Status = model.StatusTodo
				s.Require().NoError(s.store.Update(ctx, defect))
			} else {
				s.finding(ctx, epic.ID, 3, "empty-list")
			}
			svc, _ := s.closer(func() {})
			in := confirmed(c.direct, shown)
			in.CloseWithOpenSubtasks = true

			_, err := svc.Update(ctx, epic.ID.Hex(), in)

			var found *task.QAFindingsError
			s.Require().ErrorAs(err, &found, "%s older=%v", name, older)
			s.Len(found.Blockers, 2, "%s older=%v: the whole list", name, older)
			s.Empty(s.gateRead(ctx, epic.ID).StatusHistory, name)
		}
	}
}

// A finding stored after the check: with its mark the write fails, without it the second look
// takes the close back.
func (s *TaskStorageSuite) TestQAConfirm_AFindingAfterTheCheck() {
	ctx := tenantCtx(gateTenant)
	for _, marked := range []bool{true, false} {
		epic := s.epic(ctx, model.StatusReview, nil)
		seen := s.finding(ctx, epic.ID, 2, "lost-answer")
		var svc *service.TaskService
		var later bson.ObjectID
		svc, announced := s.closer(func() {
			later = s.finding(ctx, epic.ID, 3, "empty-list")
			if marked {
				_, err := svc.MarkQARound(ctx, epic.ID, later, always)
				s.Require().NoError(err)
			}
		})

		_, err := svc.Update(ctx, epic.ID.Hex(), confirmed(false, model.QABlocker{Round: 2, Key: "lost-answer"}))

		var found *task.QAFindingsError
		s.Require().ErrorAs(err, &found, "marked=%v", marked)
		stored := s.gateRead(ctx, epic.ID)
		s.NotContains(*announced, "task.completed", "marked=%v", marked)
		if marked { // the write itself failed
			s.Equal(model.StatusReview, stored.Status)
			s.Empty(stored.StatusHistory)
			s.False(stored.QAConfirmedOver(seen))
			continue
		}
		// Written and taken back: what was confirmed stays recorded, and nothing else.
		s.Equal(model.StatusInProgress, stored.Status)
		s.Equal(service.ReasonQABlocks, stored.StatusHistory[len(stored.StatusHistory)-1].Reason)
		s.True(stored.QAConfirmedOver(seen))
		s.False(stored.QAConfirmedOver(later))
		again := confirmed(false)
		again.Checkoff = true
		_, err = svc.Update(ctx, epic.ID.Hex(), again)
		s.Require().ErrorAs(err, &found, "the next close is asked again")
	}
}

func (s *TaskStorageSuite) TestQAConfirm_AFindingDuringADirectCloseStopsIt() {
	ctx := tenantCtx(gateTenant)
	epic := s.epic(ctx, model.StatusTodo, nil)
	svc, announced := s.closer(func() { s.finding(ctx, epic.ID, 1, "lost-answer") })

	_, err := svc.Update(ctx, epic.ID.Hex(), confirmed(true))

	var found *task.QAFindingsError
	s.Require().ErrorAs(err, &found)
	stored := s.gateRead(ctx, epic.ID)
	s.Equal(model.StatusReview, stored.Status, "the last step refused")
	for _, c := range stored.StatusHistory {
		s.NotEqual(model.StatusDone, c.To)
	}
	s.NotContains(*announced, "task.completed")
}

// A confirmed close stands over an open subtask and over a finding that is over at the retry;
// another subtask that opens with a new finding before the second look takes it back.
func (s *TaskStorageSuite) TestQAConfirm_WithAnOpenSubtask() {
	ctx := tenantCtx(gateTenant)
	shown := []model.QABlocker{{Round: 2, Key: "lost-answer"}, {Round: 1, Key: "lost-answer"}}
	for _, reopened := range []bool{false, true} {
		epic := s.epic(ctx, model.StatusReview, nil)
		s.epic(ctx, model.StatusTodo, &epic.ID)
		defect := s.epic(ctx, model.StatusDone, &epic.ID)
		s.accept(ctx, epic.ID, &defect.ID) // round 1: does not block while its task is done
		s.finding(ctx, epic.ID, 2, "lost-answer")
		svc, _ := s.closer(func() {
			if reopened {
				defect.Status = model.StatusTodo
				s.Require().NoError(s.store.Update(ctx, defect))
			}
		})
		in := confirmed(false, shown[0])
		in.CloseWithOpenSubtasks = true

		_, err := svc.Update(ctx, epic.ID.Hex(), in)

		if reopened {
			s.Require().Error(err)
			s.Equal(model.StatusInProgress, s.gateRead(ctx, epic.ID).Status)
			continue
		}
		s.Require().NoError(err)
		s.Equal(model.StatusDone, s.gateRead(ctx, epic.ID).Status)
	}
}
