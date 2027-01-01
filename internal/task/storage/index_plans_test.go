//go:build integration

package storage_test

import (
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg/mgtest"
	"iamhero.dev/pkg/utc"
)

// plans runs fn under the profiler on the suite's database, tasks only.
func (s *TaskStorageSuite) plans(fn func()) []mgtest.Op {
	return mgtest.Profile(s.T(), s.ses.Collection("x").Database(), "tasks", fn)
}

// An agent's claimed tasks, and the claims of an ended run, are found
// through the claim index, not by reading the tenant's tasks.
func (s *TaskStorageSuite) TestPlan_Claims() {
	const tid = "tenant-plan-claim"
	ctx := tenantCtx(tid)
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	for i, key := range []string{"PC-1", "PC-2", "PC-3"} {
		t := s.newTask(tid, key, bson.NewObjectID())
		s.Require().NoError(s.store.Create(ctx, t))
		if i == 0 {
			lease := &model.Claim{ActorID: "tok#7-100", ActorType: "agent", ClaimedAt: now, ExpiresAt: now.Add(time.Hour)}
			ok, err := s.store.SetClaim(ctx, t.ID, lease, now)
			s.Require().NoError(err)
			s.Require().True(ok)
		}
	}
	const keys = "tenantID: 1, claim.actorID: 1, claim.expiresAt: 1"
	mgtest.RequireIndex(s.T(), s.plans(func() {
		got, err := s.store.ClaimedBy(ctx, "tok#7-100-5", now)
		s.Require().NoError(err)
		s.Len(got, 1)
	}), keys)
	mgtest.RequireIndex(s.T(), s.plans(func() {
		_, err := s.store.ClaimedBy(ctx, "tok", now)
		s.Require().NoError(err)
	}), keys)
	mgtest.RequireIndex(s.T(), s.plans(func() {
		freed, err := s.store.ClearClaimsOfActors(ctx, []string{"tok"})
		s.Require().NoError(err)
		s.Len(freed, 1)
	})[:1], keys)
}

// The scheduler's candidates come from the index of repeating tasks, in
// defer order, with no sort in memory.
func (s *TaskStorageSuite) TestPlan_ScheduledRuns() {
	const tid = "tenant-plan-sched"
	ctx := tenantCtx(tid)
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	for _, key := range []string{"PS-1", "PS-2", "PS-3"} {
		t := s.newTask(tid, key, bson.NewObjectID())
		t.Status = "todo"
		t.Repeat = &model.RepeatState{Rule: model.RepeatRule{Every: 1, Unit: "day"}}
		s.Require().NoError(s.store.Create(ctx, t))
		s.Require().NoError(s.store.SetRunApproval(ctx, t.ID, &model.RunApproval{Template: "sync", At: now}))
	}
	mgtest.RequireIndex(s.T(), s.plans(func() {
		got, err := s.store.FindScheduledRuns(ctx, now, 10)
		s.Require().NoError(err)
		s.Len(got, 3)
	}), "tenantID: 1, status: 1, deferUntil: 1")
}

// With 2000 tasks and 3 open questions, the badge and the list read the 2
// tasks that have them through the partial index: no other task is touched,
// and the counter follows asking and answering.
func (s *TaskStorageSuite) TestPlan_OpenQuestions() {
	const tid = "tenant-plan-questions"
	ctx := tenantCtx(tid)
	docs := make([]any, 0, 2000)
	for i := range 2000 {
		t := s.newTask(tid, fmt.Sprintf("PQ-%d", i), bson.NewObjectID())
		t.ID = bson.NewObjectID()
		docs = append(docs, t)
	}
	_, err := s.ses.Collection("tasks").InsertMany(ctx, docs)
	s.Require().NoError(err)
	first, second := docs[0].(*model.Task), docs[1].(*model.Task)
	s.Require().NoError(s.store.AddQuestions(ctx, first.ID, 0, []model.Question{{ID: "Q1", Text: "a"}, {ID: "Q2", Text: "b"}}, 2, nil))
	s.Require().NoError(s.store.AddQuestions(ctx, second.ID, 0, []model.Question{{ID: "Q1", Text: "c"}}, 1, nil))

	const keys = "tenantID: 1, updatedAt: -1, _id: -1"
	ops := s.plans(func() {
		n, cerr := s.store.CountOpenQuestions(ctx)
		s.Require().NoError(cerr)
		s.Equal(3, n)
	})
	mgtest.RequireIndex(s.T(), ops, keys)
	s.LessOrEqual(ops[0].DocsExamined, int64(2))
	ops = s.plans(func() {
		got, lerr := s.store.ListWithOpenQuestions(ctx)
		s.Require().NoError(lerr)
		s.Len(got, 2)
	})
	mgtest.RequireIndex(s.T(), ops, keys)
	s.LessOrEqual(ops[0].DocsExamined, int64(2))

	s.Require().NoError(s.store.AnswerQuestion(ctx, first.ID, "Q1", "yes", "typed", utc.Now(), nil))
	n, err := s.store.CountOpenQuestions(ctx)
	s.Require().NoError(err)
	s.Equal(2, n)
	s.Require().NoError(s.store.AnswerQuestion(ctx, second.ID, "Q1", "yes", "typed", utc.Now(), nil))
	list, err := s.store.ListWithOpenQuestions(ctx)
	s.Require().NoError(err)
	s.Len(list, 1, "a task whose last question was answered leaves the list")
}
