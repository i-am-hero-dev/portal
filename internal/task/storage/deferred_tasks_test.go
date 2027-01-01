//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// Only open tasks of the project that a date still hides, the next one first.
func (s *TaskStorageSuite) TestFindDeferredInProject() {
	ctx := tenantCtx("tenant-defer")
	pid := bson.NewObjectID()
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	add := func(tenantID, key, status string, project bson.ObjectID, until time.Time) *model.Task {
		t := s.newTask(tenantID, key, project)
		t.Status, t.DeferUntil, t.DeferReason = status, &until, "reason of "+key
		s.Require().NoError(s.store.Create(tenantCtx(tenantID), t))
		return t
	}
	later := add("tenant-defer", "DF-1", model.StatusTodo, pid, now.Add(48*time.Hour))
	add("tenant-defer", "DF-2", model.StatusInProgress, pid, now.Add(time.Minute))
	add("tenant-defer", "DF-3", model.StatusTodo, pid, now)
	add("tenant-defer", "DF-4", model.StatusDone, pid, now.Add(time.Hour))
	add("tenant-defer", "DF-5", model.StatusCancelled, pid, now.Add(time.Hour))
	add("tenant-defer", "DF-6", model.StatusSomeday, pid, now.Add(time.Hour))
	add("tenant-defer", "DF-7", model.StatusTodo, bson.NewObjectID(), now.Add(time.Hour))
	add("tenant-defer-2", "DF-8", model.StatusTodo, pid, now.Add(time.Hour))
	gone := add("tenant-defer", "DF-9", model.StatusTodo, pid, now.Add(time.Hour))
	s.Require().NoError(s.store.SoftDelete(ctx, gone.ID))
	s.Require().NoError(s.store.Create(ctx, s.newTask("tenant-defer", "DF-10", pid)))

	got, err := s.store.FindDeferredInProject(ctx, pid, now, 10)
	s.Require().NoError(err)
	s.Require().Len(got, 2)
	s.Equal("DF-2", got[0].Key, "the next one to come back is first")
	s.Equal("DF-1", got[1].Key)
	s.Equal("reason of DF-1", got[1].DeferReason)
	s.NotEmpty(got[0].Title)

	got, err = s.store.FindDeferredInProject(ctx, pid, now, 1)
	s.Require().NoError(err)
	s.Len(got, 1)

	// An update writes the reason, and an empty one replaces it.
	later.DeferReason = ""
	s.Require().NoError(s.store.Update(ctx, later))
	stored, err := s.store.FindByID(ctx, later.ID)
	s.Require().NoError(err)
	s.Empty(stored.DeferReason)
}
