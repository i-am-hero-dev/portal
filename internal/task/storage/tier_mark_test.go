//go:build integration

package storage_test

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// stagedTask is a task with a finished actual tier, handed over again: the
// pending mark is staged on it, the way the review hook does.
func (s *TaskStorageSuite) stagedTask(ctx context.Context) *model.Task {
	t := s.newTask("tenant-a", "HERO-1", bson.NewObjectID())
	t.Status = model.StatusInProgress
	t.Tier = &tasktier.Values{Actual: tasktier.Actual{State: tasktier.StateComplete, Names: []string{"fix"}, Gen: "old"}}
	s.Require().NoError(s.store.Create(ctx, t))

	t.Status = model.StatusReview
	pending := tasktier.Actual{State: tasktier.StatePending, Gen: "new"}
	ch := tasktier.Change{Kind: tasktier.KindActual, State: tasktier.StatePending, By: tasktier.BySystem}
	t.PendingTier = &tasktier.Staged{Actual: pending, Change: ch}
	return t
}

// The move to review and the pending mark with its history entry are one
// write, also next to a link-log push (one update holds each operator once).
func (s *TaskStorageSuite) TestUpdate_StatusAndPendingMarkAreOneWrite() {
	ctx := tenantCtx("tenant-a")
	t := s.stagedTask(ctx)
	t.PendingLinkLog = []model.LinkChange{{}}
	s.Require().NoError(s.store.Update(ctx, t))
	s.Nil(t.PendingTier, "stored: not pushed again by the next Update")

	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal(model.StatusReview, got.Status)
	s.Equal(tasktier.StatePending, got.Tier.Actual.State)
	s.Equal("new", got.Tier.Actual.Gen)
	s.Len(got.Tier.History, 1)

	s.Require().NoError(s.store.Update(ctx, t))
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Len(got.Tier.History, 1, "a second Update of the same object does not push it again")
}

// An Update that fails writes nothing: the earlier complete actual, its
// history and the old status stay as they were.
func (s *TaskStorageSuite) TestUpdate_FailedWriteLeavesTheCompleteActual() {
	ctx := tenantCtx("tenant-a")
	t := s.stagedTask(ctx)

	err := s.store.Update(tenantCtx("tenant-b"), t) // another tenant: matches nothing
	s.Require().ErrorIs(err, task.ErrTaskNotFound)

	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal(model.StatusInProgress, got.Status)
	s.Equal(tasktier.StateComplete, got.Tier.Actual.State)
	s.Equal("old", got.Tier.Actual.Gen)
	s.Empty(got.Tier.History)
}
