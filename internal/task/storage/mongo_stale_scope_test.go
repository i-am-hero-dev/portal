//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func (s *TaskStorageSuite) TestFindStaleByStatus_ExcludesOtherTenantsAndProjects() {
	ctx, projectID, now := tenantCtx("tenant-stale-own"), bson.NewObjectID(), utc.Now()
	task := s.newTask("tenant-stale-own", "OWN-1", projectID)
	task.Status = model.StatusInProgress
	task.LastStatusChangeAt = timePtr(now.Add(-10 * 24 * time.Hour))
	s.Require().NoError(s.store.Create(ctx, task))

	tasks, err := s.store.FindStaleByStatus(tenantCtx("tenant-stale-foreign"), projectID, model.StatusInProgress, now)
	s.Require().NoError(err)
	s.Empty(tasks, "another tenant must not see the task")

	tasks, err = s.store.FindStaleByStatus(ctx, bson.NewObjectID(), model.StatusInProgress, now)
	s.Require().NoError(err)
	s.Empty(tasks, "an empty project has no stale tasks")
}

// A snooze writes a new lastStatusChangeAt: the next detection does not find it.
func (s *TaskStorageSuite) TestFindStaleByStatus_NotAfterTheChangeIsRenewed() {
	const tenantID = "tenant-stale-snoozed"
	ctx, projectID, now := tenantCtx(tenantID), bson.NewObjectID(), utc.Now()
	task := s.newTask(tenantID, "SNZ-1", projectID)
	task.Status = model.StatusInProgress
	task.LastStatusChangeAt = timePtr(now.Add(-10 * 24 * time.Hour))
	s.Require().NoError(s.store.Create(ctx, task))
	s.Require().NoError(s.store.MarkStale(ctx, task.ID, now, 10))
	s.Require().NoError(s.store.ClearStale(ctx, task.ID))

	read, err := s.store.FindByID(ctx, task.ID)
	s.Require().NoError(err)
	read.LastStatusChangeAt = &now
	s.Require().NoError(s.store.Update(ctx, read))

	tasks, err := s.store.FindStaleByStatus(ctx, projectID, model.StatusInProgress, now.Add(-7*24*time.Hour))
	s.Require().NoError(err)
	s.Empty(tasks)
}

// Each status is found at its own cutoff, and a task younger than that is not.
func (s *TaskStorageSuite) TestFindStaleByStatus_EveryStatusAtItsCutoff() {
	const tenantID, day = "tenant-stale-each", 24 * time.Hour
	ctx, projectID, now := tenantCtx(tenantID), bson.NewObjectID(), utc.Now()
	created := func(key, status string, days int) bson.ObjectID {
		task := s.newTask(tenantID, key, projectID)
		task.Status, task.LastStatusChangeAt = status, timePtr(now.Add(-time.Duration(days)*day))
		s.Require().NoError(s.store.Create(ctx, task))
		return task.ID
	}
	for _, c := range []struct {
		status             string
		cutoff, old, young int // days
	}{
		{model.StatusTodo, 14, 20, 13},
		{model.StatusInProgress, 7, 10, 6},
		{model.StatusReview, 5, 8, 4},
	} {
		old := created(c.status+"-old", c.status, c.old)
		created(c.status+"-young", c.status, c.young)
		tasks, err := s.store.FindStaleByStatus(ctx, projectID, c.status, now.Add(-time.Duration(c.cutoff)*day))
		s.Require().NoError(err)
		s.Require().Len(tasks, 1, c.status)
		s.Equal(old, tasks[0].ID, c.status)
	}
}

// A task that is marked already is found again, with its mark.
func (s *TaskStorageSuite) TestFindStaleByStatus_AMarkedTaskAgain() {
	const tenantID = "tenant-stale-again"
	ctx, projectID, now := tenantCtx(tenantID), bson.NewObjectID(), utc.Now()
	task, old := s.newTask(tenantID, "AGN-1", projectID), now.Add(-10*24*time.Hour)
	task.Status, task.LastStatusChangeAt = model.StatusInProgress, &old
	s.Require().NoError(s.store.Create(ctx, task))
	for _, marked := range []bool{false, true} {
		tasks, err := s.store.FindStaleByStatus(ctx, projectID, model.StatusInProgress, now.Add(-7*24*time.Hour))
		s.Require().NoError(err)
		s.Require().Len(tasks, 1)
		s.Equal(task.ID, tasks[0].ID)
		s.Equal(marked, tasks[0].IsStale())

		s.Require().NoError(s.store.MarkStale(ctx, task.ID, now, 10))
		_, err = s.ses.Collection("tasks").UpdateOne(ctx, bson.D{{Key: "_id", Value: task.ID}, {Key: "tenantID", Value: tenantID}},
			bson.D{{Key: "$set", Value: bson.D{{Key: "updatedAt", Value: old}}}})
		s.Require().NoError(err)
	}
}
