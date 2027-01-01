//go:build integration

package storage_test

import (
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/actor"
)

// sentBack stores a task whose text a reader sent back.
func (s *TaskStorageSuite) sentBack(tenantID, key string) (*model.Task, *model.Reading) {
	ctx := tenantCtx(tenantID)
	t := s.newTask(tenantID, key, bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	r := reading(t.TextHash(), "codex-1", handoffNow.Add(time.Hour))
	ok, err := s.store.SetReading(ctx, t, r, handoffNow)
	s.Require().NoError(err)
	s.Require().True(ok)
	_, err = s.store.SaveAnswer(ctx, t.ID, r.ID, "codex-1", &model.ReadingAnswer{Outcome: model.ReadingBack})
	s.Require().NoError(err)
	ok, err = s.store.PublishAnswer(ctx, t.ID, r.ID, model.ReadingBack, handoffNow)
	s.Require().NoError(err)
	s.Require().True(ok)
	t, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	return t, t.Reading
}

// A step to settle a text needs the text and its back as the caller saw them. While it
// waits no agent claims the task, a person may, and a new reading ends it.
func (s *TaskStorageSuite) TestSettleStep() {
	ctx := tenantCtx("tenant-settle-step")
	t, r := s.sentBack("tenant-settle-step", "ST-1")
	settle := func(seen *model.Task, id bson.ObjectID) bool {
		a := assignment("s-codex", handoffNow.Add(time.Hour))
		a.Settle = &id
		ok, err := s.store.SetAssignment(ctx, seen, a, nil, handoffNow)
		s.Require().NoError(err)
		return ok
	}
	s.False(settle(t, bson.NewObjectID()), "another reading")
	edited := *t
	edited.Description = "changed by the owner"
	s.Require().NoError(s.store.Update(ctx, &edited))
	s.False(settle(t, r.ID), "the task was edited since")
	t, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.True(settle(t, r.ID))

	claim := func(by actor.Type) bool {
		ok, cerr := s.store.SetClaim(ctx, t.ID, &model.Claim{ActorID: string(by), ActorType: string(by), ClaimedAt: handoffNow, ExpiresAt: handoffNow.Add(time.Hour)}, handoffNow)
		s.Require().NoError(cerr)
		return ok
	}
	s.False(claim(actor.TypeAgent), "a claim would end the step")
	now, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().NotNil(now.Assignment)
	s.Nil(now.Claim)

	ok, err := s.store.SetReading(ctx, now, reading("another", "codex-2", handoffNow.Add(time.Hour)), handoffNow)
	s.Require().NoError(err)
	s.True(ok)
	now, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Nil(now.Assignment, "the text it settles is another one now")
	s.Equal(model.EndTextSettled, now.LastAssignmentEnd.How)

	person, _ := s.sentBack("tenant-settle-step", "ST-2")
	id := person.Reading.ID
	a := assignment("s-codex", handoffNow.Add(time.Hour))
	a.Settle, t = &id, person
	ok, err = s.store.SetAssignment(ctx, person, a, nil, handoffNow)
	s.Require().NoError(err)
	s.True(ok)
	s.True(claim(actor.TypeUser), "a person may")
}

// A session that gave the step back does not get it again for this back. The end of an old
// assignment leaves the one after it.
func (s *TaskStorageSuite) TestSettleStep_GivenBack() {
	ctx := tenantCtx("tenant-settle-back")
	t, r := s.sentBack("tenant-settle-back", "SB-1")
	assign := func(session string) (*model.Assignment, bool) {
		seen, err := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
		a := assignment(session, handoffNow.Add(time.Hour))
		a.Settle = &r.ID
		ok, err := s.store.SetAssignment(ctx, seen, a, nil, handoffNow)
		s.Require().NoError(err)
		return a, ok
	}
	old, ok := assign("s-codex")
	s.True(ok)
	ok, err := s.store.RefuseAssignment(ctx, t.ID, old.ID, nil, handoffNow.Add(time.Minute))
	s.Require().NoError(err)
	s.True(ok)
	_, ok = assign("s-codex")
	s.False(ok, "given back by this session")
	answered := func(n int, at time.Time) {
		q := model.Question{ID: fmt.Sprintf("Q%d", n), Text: "Blue?", Answer: "Yes.", AnsweredAt: &at}
		s.Require().NoError(s.store.AddQuestions(ctx, t.ID, n-1, []model.Question{q}, n, nil))
	}
	answered(1, handoffNow.Add(time.Minute))
	_, ok = assign("s-codex")
	s.False(ok, "an answer of the same millisecond came before it was given back")
	answered(2, handoffNow.Add(time.Minute+time.Millisecond))
	again, ok := assign("s-codex")
	s.True(ok, "the owner answered since")
	ok, err = s.store.ClearAssignment(ctx, t.ID, again, model.EndWithdrawn, handoffNow)
	s.Require().NoError(err)
	s.True(ok)
	_, ok = assign("s-other")
	s.True(ok, "another one gets it")

	ok, err = s.store.ClearAssignment(ctx, t.ID, old, model.EndWithdrawn, handoffNow)
	s.Require().NoError(err)
	s.False(ok)
	now, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal("s-other", now.Assignment.SessionID)
}

// A save of what was read before another writer raised the revision is refused.
func (s *TaskStorageSuite) TestRevisions_RaiseRefusesAnEarlierRead() {
	ctx := tenantCtx("tenant-raise")
	t := s.newTask("tenant-raise", "RA-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	seen, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	rev := seen.Rev
	seen.PendingRev = &rev
	s.Require().NoError(storage.NewRevisions(s.ses).Raise(ctx, "tenant-raise", t.ID))
	seen.Title = "moved"
	s.Require().ErrorIs(s.store.Update(ctx, seen), task.ErrTaskChanged)
}
