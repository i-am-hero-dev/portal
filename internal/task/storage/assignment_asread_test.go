//go:build integration

package storage_test

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// assign writes a for the task as it is now, as the service does.
func (s *TaskStorageSuite) assignAsRead(ctx context.Context, t *model.Task, a *model.Assignment, when *task.AssignWhen, now time.Time) (bool, error) {
	read, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	return s.store.SetAssignment(ctx, read, a, when, now)
}

// An assignment is written only for the current one and the newest end that were read.
func (s *TaskStorageSuite) TestHandoff_SetAssignmentAsChecked() {
	ctx := tenantCtx("tenant-handoff-checked")
	t := s.newTask("tenant-handoff-checked", "HK-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	read := func() *model.Task {
		got, err := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
		return got
	}
	now := utc.Now()
	write := func(seen *model.Task) bool {
		ok, err := s.store.SetAssignment(ctx, seen, assignment("s2", now.Add(time.Hour)), nil, now)
		s.Require().NoError(err)
		return ok
	}
	free := read()
	other := assignment("s1", now.Add(time.Hour))
	ok, err := s.assignAsRead(ctx, t, other, nil, now)
	s.Require().NoError(err)
	s.Require().True(ok)
	ok, err = s.store.RefuseAssignment(ctx, t.ID, other.ID, nil, now)
	s.Require().NoError(err)
	s.Require().True(ok)
	s.False(write(free), "assigned and refused since it was read as free")
	ran := assignment("s3", now.Add(-time.Minute))
	ok, err = s.assignAsRead(ctx, t, ran, nil, now)
	s.Require().NoError(err)
	s.Require().True(ok)
	expired := read()
	s.True(write(expired), "as read: one that ran out gives way")
	s.False(write(expired), "it is no longer the current one")
}

// A withdrawal takes only while the assignment runs, and cancelling keeps one that ran out.
func (s *TaskStorageSuite) TestHandoff_WithdrawOnlyWhileActive() {
	ctx := tenantCtx("tenant-handoff-active")
	t := s.newTask("tenant-handoff-active", "HW-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	now := utc.Now()
	ran := assignment("s", now.Add(-time.Second))
	ok, err := s.assignAsRead(ctx, t, ran, nil, now.Add(-time.Minute))
	s.Require().NoError(err)
	s.Require().True(ok)
	ok, err = s.store.ClearAssignment(ctx, t.ID, ran, model.EndWithdrawn, now.Add(-time.Minute))
	s.Require().NoError(err)
	s.False(ok, "it ran out before the write, whatever the caller read")
	ok, err = s.store.DropAssignment(ctx, t.ID, ran)
	s.Require().NoError(err)
	s.False(ok)
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal(model.EndExpired, got.NewestEnd(utc.Now()).How)
}
