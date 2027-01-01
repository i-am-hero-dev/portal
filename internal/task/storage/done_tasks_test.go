//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// The done tasks of one project and one stretch of time: the end is left out,
// and so are open, deleted, other projects' and other tenants' tasks.
func (s *TaskStorageSuite) TestFindDoneInProject() {
	ctx := tenantCtx("tenant-done")
	pid := bson.NewObjectID()
	from := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 0, 7)
	add := func(tenantID, key string, project bson.ObjectID, at time.Time) *model.Task {
		t := s.newTask(tenantID, key, project)
		t.Status, t.CompletedAt = model.StatusDone, &at
		s.Require().NoError(s.store.Create(tenantCtx(tenantID), t))
		return t
	}
	add("tenant-done", "DN-1", pid, from)
	add("tenant-done", "DN-2", pid, to.Add(-time.Second))
	add("tenant-done", "DN-3", pid, to)
	add("tenant-done", "DN-4", bson.NewObjectID(), from)
	add("tenant-done-2", "DN-5", pid, from)
	gone := add("tenant-done", "DN-6", pid, from)
	s.Require().NoError(s.store.SoftDelete(ctx, gone.ID))
	s.Require().NoError(s.store.Create(ctx, s.newTask("tenant-done", "DN-7", pid)))

	got, err := s.store.FindDoneInProject(ctx, pid, from, to)
	s.Require().NoError(err)
	s.Require().Len(got, 2)
	s.Equal("DN-2", got[0].Key, "newest first")
	s.Equal("DN-1", got[1].Key)
	s.NotEmpty(got[0].Title)
	s.Require().NotNil(got[0].CompletedAt)
}
