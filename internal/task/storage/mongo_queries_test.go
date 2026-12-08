//go:build integration

// mongo_queries_test.go — integration tests for the time-range queries added
// in mongo_queries.go: FindCompletedSince, FindCreatedSince, and FindStale.
// These queries are the data source for the context recovery feature.
package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// TestFindCompletedSince_ReturnsOnlyCompletedAfterDate seeds tasks with varying
// completion times and verifies that only tasks whose statusHistory contains a
// "done" transition after the since timestamp are returned.
func (s *TaskStorageSuite) TestFindCompletedSince_ReturnsOnlyCompletedAfterDate() {
	const tenantID = "tenant-completed-since"
	ctx := tenantCtx(tenantID)
	projectID := bson.NewObjectID()
	since := utc.Now().Add(-3 * 24 * time.Hour)

	// Task completed recently — should be returned.
	recentDone := s.newTask(tenantID, "CS-1", projectID)
	recentDone.Status = model.StatusDone
	recentDone.StatusHistory = []model.StatusChange{
		{From: model.StatusTodo, To: model.StatusDone, ChangedAt: utc.Now().Add(-1 * 24 * time.Hour)},
	}
	s.Require().NoError(s.store.Create(ctx, recentDone))

	// Task completed before the since boundary — must be excluded.
	oldDone := s.newTask(tenantID, "CS-2", projectID)
	oldDone.Status = model.StatusDone
	oldDone.StatusHistory = []model.StatusChange{
		{From: model.StatusTodo, To: model.StatusDone, ChangedAt: utc.Now().Add(-5 * 24 * time.Hour)},
	}
	s.Require().NoError(s.store.Create(ctx, oldDone))

	// Task still in progress — must be excluded regardless of time.
	inProgress := s.newTask(tenantID, "CS-3", projectID)
	inProgress.Status = model.StatusInProgress
	s.Require().NoError(s.store.Create(ctx, inProgress))

	tasks, err := s.store.FindCompletedSince(ctx, projectID, since)
	s.Require().NoError(err)
	s.Require().Len(tasks, 1)
	s.Equal("CS-1", tasks[0].Key)
}

// TestFindCompletedSince_ExcludesOtherTenants seeds a completed task for
// tenant A and verifies that tenant B's query returns nothing for the same
// projectID — tenant isolation must be enforced at the query level.
func (s *TaskStorageSuite) TestFindCompletedSince_ExcludesOtherTenants() {
	projectID := bson.NewObjectID()
	since := utc.Now().Add(-24 * time.Hour)

	ctxA := tenantCtx("tenant-iso-a-cs")
	taskA := s.newTask("tenant-iso-a-cs", "ISO-1", projectID)
	taskA.Status = model.StatusDone
	taskA.StatusHistory = []model.StatusChange{
		{From: model.StatusTodo, To: model.StatusDone, ChangedAt: utc.Now().Add(-1 * time.Hour)},
	}
	s.Require().NoError(s.store.Create(ctxA, taskA))

	// Tenant B queries the same project — must get nothing.
	ctxB := tenantCtx("tenant-iso-b-cs")
	tasks, err := s.store.FindCompletedSince(ctxB, projectID, since)
	s.Require().NoError(err)
	s.Empty(tasks, "tenant B must not see tenant A's completed tasks")
}

// TestFindCreatedSince_Works seeds tasks at different creation times and
// verifies that only tasks created after the since boundary are returned.
func (s *TaskStorageSuite) TestFindCreatedSince_Works() {
	const tenantID = "tenant-created-since"
	ctx := tenantCtx(tenantID)
	projectID := bson.NewObjectID()

	// Inject controlled time function so creation timestamps are predictable.
	now := utc.Now()
	since := now.Add(-2 * 24 * time.Hour)

	// Create a task "in the future" (after since) by inserting then verifying createdAt.
	recentTask := s.newTask(tenantID, "CR-1", projectID)
	s.store.SetTimeFn(func() time.Time { return now.Add(-1 * 24 * time.Hour) })
	s.Require().NoError(s.store.Create(ctx, recentTask))

	// Create a task before the since boundary.
	oldTask := s.newTask(tenantID, "CR-2", projectID)
	s.store.SetTimeFn(func() time.Time { return now.Add(-4 * 24 * time.Hour) })
	s.Require().NoError(s.store.Create(ctx, oldTask))

	// Reset to real time function.
	s.store.SetTimeFn(utc.DefaultTimeFn())

	tasks, err := s.store.FindCreatedSince(ctx, projectID, since)
	s.Require().NoError(err)
	s.Require().Len(tasks, 1)
	s.Equal("CR-1", tasks[0].Key)
}

// TestFindStale_ReturnsInProgressOlderThanThreshold seeds in-progress tasks with
// varying last-status-change ages and verifies that only tasks unchanged beyond
// the staleDays threshold are returned.
func (s *TaskStorageSuite) TestFindStale_ReturnsInProgressOlderThanThreshold() {
	const tenantID = "tenant-stale"
	ctx := tenantCtx(tenantID)
	projectID := bson.NewObjectID()

	now := utc.Now()

	// Stale task: in_progress with last change 10 days ago (threshold = 7).
	staleTask := s.newTask(tenantID, "ST-1", projectID)
	staleTask.Status = model.StatusInProgress
	staleTask.StatusHistory = []model.StatusChange{
		{From: model.StatusTodo, To: model.StatusInProgress, ChangedAt: now.Add(-10 * 24 * time.Hour)},
	}
	s.Require().NoError(s.store.Create(ctx, staleTask))

	// Active task: in_progress but updated 2 days ago — not stale yet.
	activeTask := s.newTask(tenantID, "ST-2", projectID)
	activeTask.Status = model.StatusInProgress
	activeTask.StatusHistory = []model.StatusChange{
		{From: model.StatusTodo, To: model.StatusInProgress, ChangedAt: now.Add(-2 * 24 * time.Hour)},
	}
	s.Require().NoError(s.store.Create(ctx, activeTask))

	// Done task: must be excluded regardless of age.
	doneTask := s.newTask(tenantID, "ST-3", projectID)
	doneTask.Status = model.StatusDone
	doneTask.StatusHistory = []model.StatusChange{
		{From: model.StatusInProgress, To: model.StatusDone, ChangedAt: now.Add(-15 * 24 * time.Hour)},
	}
	s.Require().NoError(s.store.Create(ctx, doneTask))

	// Inject time function so FindStale sees now as the reference point.
	s.store.SetTimeFn(func() time.Time { return now })

	const staleDays = 7
	tasks, err := s.store.FindStale(ctx, projectID, staleDays)
	s.Require().NoError(err)
	s.Require().Len(tasks, 1, "only the task with no recent status change must be returned")
	s.Equal("ST-1", tasks[0].Key)

	// Reset time function.
	s.store.SetTimeFn(utc.DefaultTimeFn())
}
