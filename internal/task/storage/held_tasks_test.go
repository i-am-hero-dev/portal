//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// The hub settles only what these queries return: the open tasks that wait for a task,
// those that are on hold, and at its start every open task that may wait.
func (s *TaskStorageSuite) TestHeld_WhatMayWait() {
	ctx, project, now := tenantCtx("tenant-held"), bson.NewObjectID(), utc.Now()
	other := bson.NewObjectID()
	add := func(tenantID, key string, edit func(*model.Task)) bson.ObjectID {
		t := s.newTask(tenantID, key, project)
		t.StatusHistory = nil
		edit(t)
		s.Require().NoError(s.store.Create(tenantCtx(tenantID), t))
		return t.ID
	}
	plain := add("tenant-held", "HLD-1", func(*model.Task) {})
	depends := add("tenant-held", "HLD-2", func(t *model.Task) { t.DependsOn = []bson.ObjectID{other} })
	byHand := add("tenant-held", "HLD-3", func(t *model.Task) {
		t.Status, t.HeldFrom = model.StatusHold, model.StatusTodo
		t.HeldBy = &model.HeldReason{Kind: model.HeldTask, TaskID: other}
	})
	review := add("tenant-held", "HLD-4", func(t *model.Task) { t.Status = model.StatusReview })
	sentBack := add("tenant-held", "HLD-5", func(t *model.Task) {
		t.Status = model.StatusInProgress
		t.StatusHistory = []model.StatusChange{{From: model.StatusInProgress, To: model.StatusReview, ChangedAt: now}}
	})
	asked := add("tenant-held", "HLD-6", func(t *model.Task) { t.Questions = []model.Question{{ID: "Q1"}} })
	add("tenant-held", "HLD-7", func(t *model.Task) { t.Status, t.DependsOn = model.StatusDone, []bson.ObjectID{other} })
	add("tenant-held", "HLD-8", func(t *model.Task) { t.Status, t.DependsOn = model.StatusSomeday, []bson.ObjectID{other} })
	gone := add("tenant-held", "HLD-9", func(t *model.Task) { t.DependsOn = []bson.ObjectID{other} })
	s.Require().NoError(s.store.SoftDelete(ctx, gone))
	foreign := add("tenant-else", "ELS-1", func(t *model.Task) {
		t.Status, t.HeldFrom, t.DependsOn = model.StatusHold, model.StatusTodo, []bson.ObjectID{other}
	})

	waiting, err := s.store.FindWaitingFor(ctx, other)
	s.Require().NoError(err)
	s.ElementsMatch([]bson.ObjectID{depends, byHand}, waiting)

	held, err := s.store.FindAllHeld(ctx)
	s.Require().NoError(err)
	s.Equal([]bson.ObjectID{byHand}, held)

	all, err := s.store.FindMayBeHeldAnywhere(ctx)
	s.Require().NoError(err)
	got := map[bson.ObjectID]string{}
	for _, t := range all {
		got[t.ID] = t.TenantID
	}
	s.Equal(map[bson.ObjectID]string{
		depends: "tenant-held", byHand: "tenant-held", review: "tenant-held",
		sentBack: "tenant-held", asked: "tenant-held", foreign: "tenant-else",
	}, got)
	s.NotContains(got, plain)
}

// The owner and an agent answer the same open question: the first write wins whole, the
// other one is refused.
func (s *TaskStorageSuite) TestQuestions_OneAnswerWins() {
	ctx := tenantCtx("tenant-one-answer")
	t := s.newTask("tenant-one-answer", "ONE-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	qs := []model.Question{{ID: "Q1", Text: "a?", AskedAt: utc.Now()}, {ID: "Q2", Text: "b?", AskedAt: utc.Now()}}
	s.Require().NoError(s.store.AddQuestions(ctx, t.ID, 0, qs, 2, nil))
	agreed := &model.SettledAnswer{Answer: "Yes.", Kind: model.KindInstall, Positions: []model.Position{{CommentID: "a", Model: "Claude"}}, By: "agent"}

	s.Require().NoError(s.store.AnswerQuestion(ctx, t.ID, "Q1", "No.", model.AnswerOwn, utc.Now(), nil))
	err := s.store.SettleQuestion(ctx, t.ID, "Q1", agreed, model.AnswerAgreed, utc.Now(), nil)
	var de *errx.Error
	s.Require().ErrorAs(err, &de)
	s.Equal(errx.KindConflict, de.Kind())
	s.Require().NoError(s.store.SettleQuestion(ctx, t.ID, "Q2", agreed, model.AnswerAgreed, utc.Now(), nil))
	s.Require().ErrorAs(s.store.AnswerQuestion(ctx, t.ID, "Q2", "No.", model.AnswerOwn, utc.Now(), nil), &de)

	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	first, second := got.Questions[0], got.Questions[1]
	s.Equal([]string{"No.", model.AnswerOwn, "", ""}, []string{first.Answer, first.AnsweredWith, first.RecordedBy, first.Kind})
	s.Empty(first.Positions)
	s.Equal([]string{"Yes.", model.AnswerAgreed, "agent", model.KindInstall}, []string{second.Answer, second.AnsweredWith, second.RecordedBy, second.Kind})
	s.Len(second.Positions, 1)
}
