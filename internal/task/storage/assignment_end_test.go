//go:build integration

package storage_test

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// ending stores a task with an assignment of the session until then.
func (s *TaskStorageSuite) ending(tid, key, session string, until time.Time) (context.Context, *model.Task, *model.Assignment) {
	ctx := tenantCtx(tid)
	t := s.newTask(tid, key, bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	a := assignment(session, until)
	s.assign(ctx, t, a, handoffNow)
	return ctx, t, a
}

func (s *TaskStorageSuite) assign(ctx context.Context, t *model.Task, a *model.Assignment, now time.Time) {
	ok, err := s.assignAsRead(ctx, t, a, nil, now)
	s.Require().NoError(err)
	s.Require().True(ok)
}

func (s *TaskStorageSuite) claims(ctx context.Context, t *model.Task, at time.Time) {
	ok, err := s.store.SetClaim(ctx, t.ID, &model.Claim{ActorID: "tok", ActorType: "agent", ClaimedAt: at, ExpiresAt: at.Add(time.Hour)}, at)
	s.Require().NoError(err)
	s.Require().True(ok)
}

func (s *TaskStorageSuite) stored(ctx context.Context, t *model.Task) *model.Task {
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	return got
}

// An end of an assignment that another one replaced, or a claim ended, changes nothing.
func (s *TaskStorageSuite) TestAssignmentEnd_ALateEndTouchesNothing() {
	ctx, t, first := s.ending("tenant-end-late", "EL-1", "s", handoffNow.Add(time.Minute))
	later := handoffNow.Add(2 * time.Minute)
	second := assignment("s", later.Add(time.Hour))
	s.assign(ctx, t, second, later)
	before := s.stored(ctx, t)
	for _, end := range []func() (bool, error){
		func() (bool, error) { return s.store.RefuseAssignment(ctx, t.ID, first.ID, nil, later) },
		func() (bool, error) {
			return s.store.ClearAssignment(ctx, t.ID, first, model.EndWithdrawn, later)
		},
		func() (bool, error) { return s.store.DropAssignment(ctx, t.ID, first) },
	} {
		ok, err := end()
		s.Require().NoError(err)
		s.False(ok)
	}
	got := s.stored(ctx, t)
	s.Equal(second.ID, got.Assignment.ID)
	s.Equal(before.LastAssignmentEnd, got.LastAssignmentEnd)

	s.claims(ctx, t, later)
	ok, err := s.store.RefuseAssignment(ctx, t.ID, second.ID, nil, later)
	s.Require().NoError(err)
	s.False(ok, "one end of two writers")
	end := s.stored(ctx, t).LastAssignmentEnd
	s.Equal(second.ID, end.ID)
	s.Equal(model.EndClaimed, end.How)
	s.True(later.Equal(end.EndedAt))
}

func (s *TaskStorageSuite) TestAssignmentEnd_AnExpiredOneIsKeptOnReplaceAndClaim() {
	ran := handoffNow.Add(time.Minute)
	later := handoffNow.Add(time.Hour)
	ctx, t, a := s.ending("tenant-end-ran", "ER-1", "first", ran)
	s.assign(ctx, t, assignment("second", later.Add(time.Hour)), later)
	end := s.stored(ctx, t).LastAssignmentEnd
	s.Equal(a.ID, end.ID)
	s.Equal("first", end.SessionID)
	s.Equal(model.EndExpired, end.How)
	s.True(ran.Equal(end.EndedAt))

	ctx, t, a = s.ending("tenant-end-claim", "EC-1", "first", ran)
	s.claims(ctx, t, later)
	got := s.stored(ctx, t)
	s.Nil(got.Assignment)
	s.Equal(a.ID, got.LastAssignmentEnd.ID)
	s.Equal(model.EndExpired, got.LastAssignmentEnd.How)
	s.True(ran.Equal(got.LastAssignmentEnd.EndedAt))
	s.Len(got.ClaimStarts, 1)
}

// The message was never sent: the new assignment leaves no end, the one before stays.
func (s *TaskStorageSuite) TestAssignmentEnd_AnUnsentOneLeavesNoEnd() {
	ctx, t, first := s.ending("tenant-end-unsent", "EU-1", "first", handoffNow.Add(time.Minute))
	later := handoffNow.Add(time.Hour)
	second := assignment("second", later.Add(time.Hour))
	s.assign(ctx, t, second, later)
	ok, err := s.store.DropAssignment(ctx, t.ID, second)
	s.Require().NoError(err)
	s.True(ok)
	got := s.stored(ctx, t)
	s.Nil(got.Assignment)
	s.Equal(first.ID, got.LastAssignmentEnd.ID)
}

func (s *TaskStorageSuite) TestAssignmentEnd_RefusedAndWithdrawn() {
	later := handoffNow.Add(time.Hour)
	ctx, t, a := s.ending("tenant-end-refused", "EF-1", "s", handoffNow.Add(time.Minute))
	comment := bson.NewObjectID()
	ok, err := s.store.RefuseAssignment(ctx, t.ID, a.ID, &comment, later)
	s.Require().NoError(err)
	s.True(ok)
	end := s.stored(ctx, t).LastAssignmentEnd
	s.Equal(model.EndRefused, end.How, "also past its time")
	s.True(later.Equal(end.EndedAt))
	s.Equal(&comment, end.Comment)

	ctx, t, a = s.ending("tenant-end-withdrawn", "EW-1", "s", later)
	ok, err = s.store.ClearAssignment(ctx, t.ID, a, model.EndWithdrawn, handoffNow)
	s.Require().NoError(err)
	s.True(ok)
	s.Equal(model.EndWithdrawn, s.stored(ctx, t).LastAssignmentEnd.How)
}

func (s *TaskStorageSuite) TestAssignmentEnd_TheRecallMarkFollowsTheID() {
	ctx, t, first := s.ending("tenant-end-recall", "EM-1", "first", handoffNow.Add(time.Minute))
	s.Require().NoError(s.store.MarkRecalled(ctx, t.ID, first.ID))
	s.True(s.stored(ctx, t).Assignment.Recalled)
	later := handoffNow.Add(time.Hour)
	second := assignment("second", later.Add(time.Minute))
	s.assign(ctx, t, second, later)
	got := s.stored(ctx, t)
	s.True(got.LastAssignmentEnd.Recalled, "the mark goes along")
	s.False(got.Assignment.Recalled)

	s.assign(ctx, t, assignment("third", later.Add(2*time.Hour)), later.Add(time.Hour))
	s.Require().NoError(s.store.MarkRecalled(ctx, t.ID, first.ID))
	got = s.stored(ctx, t)
	s.Equal(second.ID, got.LastAssignmentEnd.ID)
	s.False(got.LastAssignmentEnd.Recalled)
	s.False(got.Assignment.Recalled)
	s.Require().NoError(s.store.MarkRecalled(ctx, t.ID, second.ID))
	s.True(s.stored(ctx, t).LastAssignmentEnd.Recalled)
}

func (s *TaskStorageSuite) TestAssignmentEnd_OldTasks() {
	ctx := tenantCtx("tenant-end-old")
	t := s.newTask("tenant-end-old", "EO-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	s.Nil(s.stored(ctx, t).NewestEnd(handoffNow))
	s.claims(ctx, t, handoffNow)
	s.Nil(s.stored(ctx, t).LastAssignmentEnd)
}

func (s *TaskStorageSuite) TestAssignmentEnd_FoundWhileYoung() {
	ctx := tenantCtx("tenant-end-found")
	ran := handoffNow.Add(time.Minute)
	_, t, _ := s.ending("tenant-end-found", "EY-1", "s", ran)
	found := func(since, now time.Time) int {
		got, err := s.store.FindEnded(ctx, &t.ProjectID, since, now, 10)
		s.Require().NoError(err)
		return len(got)
	}
	s.Equal(0, found(handoffNow, handoffNow), "still waits")
	s.Equal(1, found(handoffNow, ran), "ran out, nobody wrote it")
	s.Equal(0, found(ran, ran), "at exactly its age it is gone")
	s.claims(ctx, t, ran.Add(time.Minute))
	s.Equal(1, found(handoffNow, ran.Add(time.Minute)))
	newer := s.newTask("tenant-end-found", "EY-2", t.ProjectID)
	newer.Number = 2
	s.Require().NoError(s.store.Create(ctx, newer))
	s.assign(ctx, newer, assignment("s", ran.Add(time.Second)), handoffNow)
	got, err := s.store.FindEnded(ctx, &t.ProjectID, handoffNow, ran.Add(time.Minute), 1)
	s.Require().NoError(err)
	s.Require().Len(got, 1)
	s.Equal(newer.ID, got[0].ID, "over the limit the newest end stays")
	other := bson.NewObjectID()
	got, err = s.store.FindEnded(ctx, &other, handoffNow, ran.Add(time.Minute), 10)
	s.Require().NoError(err)
	s.Empty(got, "another project")
	_, err = s.ses.Collection("tasks").UpdateByID(ctx, t.ID, bson.M{"$set": bson.M{"status": "done"}})
	s.Require().NoError(err)
	s.Equal(1, found(handoffNow, ran.Add(time.Minute)), "the closed one is left out")
}
