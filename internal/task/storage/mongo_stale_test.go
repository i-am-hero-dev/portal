//go:build integration

// mongo_stale_test.go — integration tests for stale task storage queries:
// FindStaleByStatus, MarkStale, ClearStale, FindStaleByProject.
// Uses the TaskStorageSuite from suite_test.go (dockertest + real MongoDB).
package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// TestFindStaleByStatus_ReturnsOnlyMatchingStatus seeds tasks in different statuses
// and verifies that only tasks matching the queried status with old lastStatusChangeAt
// are returned.
func (s *TaskStorageSuite) TestFindStaleByStatus_ReturnsOnlyMatchingStatus() {
	const tenantID = "tenant-stale-status"
	ctx := tenantCtx(tenantID)
	projectID := bson.NewObjectID()
	now := utc.Now()
	cutoff := now.Add(-7 * 24 * time.Hour)

	// In-progress task with old lastStatusChangeAt — should match.
	stale := s.newTask(tenantID, "SS-1", projectID)
	stale.Status = model.StatusInProgress
	stale.LastStatusChangeAt = timePtr(now.Add(-10 * 24 * time.Hour))
	s.Require().NoError(s.store.Create(ctx, stale))

	// Todo task with old lastStatusChangeAt — different status, must NOT match.
	todoOld := s.newTask(tenantID, "SS-2", projectID)
	todoOld.Status = model.StatusTodo
	todoOld.LastStatusChangeAt = timePtr(now.Add(-20 * 24 * time.Hour))
	s.Require().NoError(s.store.Create(ctx, todoOld))

	// In-progress task with recent lastStatusChangeAt — under threshold.
	fresh := s.newTask(tenantID, "SS-3", projectID)
	fresh.Status = model.StatusInProgress
	fresh.LastStatusChangeAt = timePtr(now.Add(-2 * 24 * time.Hour))
	s.Require().NoError(s.store.Create(ctx, fresh))

	tasks, err := s.store.FindStaleByStatus(ctx, projectID, model.StatusInProgress, cutoff)
	s.Require().NoError(err)
	s.Require().Len(tasks, 1)
	s.Equal("SS-1", tasks[0].Key)
}

// TestFindStaleByStatus_UsesLastStatusChangeAt_NotAnyHistoryEntry is the critical
// correctness test (Murat). A task with multiple StatusHistory entries must be
// evaluated by its denormalized lastStatusChangeAt, not any arbitrary history entry.
func (s *TaskStorageSuite) TestFindStaleByStatus_UsesLastStatusChangeAt_NotAnyHistoryEntry() {
	const tenantID = "tenant-stale-history"
	ctx := tenantCtx(tenantID)
	projectID := bson.NewObjectID()
	now := utc.Now()
	cutoff := now.Add(-7 * 24 * time.Hour)

	// Task with old history entries but recent lastStatusChangeAt (1 day ago).
	// StatusHistory: [{in_progress, 30d ago}, {review, 2d ago}, {in_progress, 1d ago}]
	// lastStatusChangeAt = 1d ago → NOT stale for a 7d threshold.
	task := s.newTask(tenantID, "SH-1", projectID)
	task.Status = model.StatusInProgress
	task.StatusHistory = []model.StatusChange{
		{From: model.StatusTodo, To: model.StatusInProgress, ChangedAt: now.Add(-30 * 24 * time.Hour)},
		{From: model.StatusInProgress, To: model.StatusReview, ChangedAt: now.Add(-2 * 24 * time.Hour)},
		{From: model.StatusReview, To: model.StatusInProgress, ChangedAt: now.Add(-1 * 24 * time.Hour)},
	}
	task.LastStatusChangeAt = timePtr(now.Add(-1 * 24 * time.Hour))
	s.Require().NoError(s.store.Create(ctx, task))

	tasks, err := s.store.FindStaleByStatus(ctx, projectID, model.StatusInProgress, cutoff)
	s.Require().NoError(err)
	s.Empty(tasks, "task with recent lastStatusChangeAt must NOT be returned as stale")
}

// TestFindStaleByStatus_ExcludesSoftDeleted verifies that soft-deleted tasks are
// excluded from stale queries even if they meet the staleness criteria.
func (s *TaskStorageSuite) TestFindStaleByStatus_ExcludesSoftDeleted() {
	const tenantID = "tenant-stale-deleted"
	ctx := tenantCtx(tenantID)
	projectID := bson.NewObjectID()
	now := utc.Now()
	cutoff := now.Add(-7 * 24 * time.Hour)

	// Soft-deleted task that would otherwise be stale.
	deleted := s.newTask(tenantID, "SD-1", projectID)
	deleted.Status = model.StatusInProgress
	deleted.LastStatusChangeAt = timePtr(now.Add(-15 * 24 * time.Hour))
	s.Require().NoError(s.store.Create(ctx, deleted))
	s.Require().NoError(s.store.SoftDelete(ctx, deleted.ID))

	tasks, err := s.store.FindStaleByStatus(ctx, projectID, model.StatusInProgress, cutoff)
	s.Require().NoError(err)
	s.Empty(tasks, "soft-deleted tasks must be excluded from stale queries")
}

// TestMarkStale_SetsFields_Atomically verifies that MarkStale only sets staleAt
// and daysSinceLastChange without overwriting other task fields.
func (s *TaskStorageSuite) TestMarkStale_SetsFields_Atomically() {
	const tenantID = "tenant-mark-stale"
	ctx := tenantCtx(tenantID)
	projectID := bson.NewObjectID()
	now := utc.Now()

	task := s.newTask(tenantID, "MS-1", projectID)
	task.Title = "Original Title"
	task.Description = "Original Description"
	task.Status = model.StatusInProgress
	s.Require().NoError(s.store.Create(ctx, task))

	err := s.store.MarkStale(ctx, task.ID, now, 10)
	s.Require().NoError(err)

	loaded, err := s.store.FindByID(ctx, task.ID)
	s.Require().NoError(err)

	// Staleness fields must be set.
	s.Require().NotNil(loaded.StaleAt)
	s.Equal(10, loaded.DaysSinceLastChange)

	// Other fields must be preserved.
	s.Equal("Original Title", loaded.Title)
	s.Equal("Original Description", loaded.Description)
	s.Equal(model.StatusInProgress, loaded.Status)
}

// TestMarkStale_Idempotent verifies that calling MarkStale twice on the same task
// updates the values without error.
func (s *TaskStorageSuite) TestMarkStale_Idempotent() {
	const tenantID = "tenant-mark-idem"
	ctx := tenantCtx(tenantID)
	projectID := bson.NewObjectID()
	now := utc.Now()

	task := s.newTask(tenantID, "MI-1", projectID)
	task.Status = model.StatusInProgress
	s.Require().NoError(s.store.Create(ctx, task))

	// First mark.
	s.Require().NoError(s.store.MarkStale(ctx, task.ID, now, 10))

	// Second mark with updated days — must succeed and update.
	s.Require().NoError(s.store.MarkStale(ctx, task.ID, now, 11))

	loaded, err := s.store.FindByID(ctx, task.ID)
	s.Require().NoError(err)
	s.Equal(11, loaded.DaysSinceLastChange)
}

// TestClearStale_RemovesFields verifies that ClearStale removes staleAt and
// daysSinceLastChange from a previously marked task.
func (s *TaskStorageSuite) TestClearStale_RemovesFields() {
	const tenantID = "tenant-clear-stale"
	ctx := tenantCtx(tenantID)
	projectID := bson.NewObjectID()
	now := utc.Now()

	task := s.newTask(tenantID, "CL-1", projectID)
	task.Status = model.StatusInProgress
	s.Require().NoError(s.store.Create(ctx, task))
	s.Require().NoError(s.store.MarkStale(ctx, task.ID, now, 10))

	err := s.store.ClearStale(ctx, task.ID)
	s.Require().NoError(err)

	loaded, err := s.store.FindByID(ctx, task.ID)
	s.Require().NoError(err)
	s.Nil(loaded.StaleAt, "staleAt must be nil after ClearStale")
	s.Equal(0, loaded.DaysSinceLastChange, "daysSinceLastChange must be 0 after ClearStale")
}

// TestFindStaleByProject_SortedByDays verifies that FindStaleByProject returns
// tasks sorted by daysSinceLastChange descending (most stale first).
func (s *TaskStorageSuite) TestFindStaleByProject_SortedByDays() {
	const tenantID = "tenant-stale-project"
	ctx := tenantCtx(tenantID)
	projectID := bson.NewObjectID()
	now := utc.Now()

	// Create two stale tasks with different staleness.
	t1 := s.newTask(tenantID, "SP-1", projectID)
	t1.Status = model.StatusInProgress
	s.Require().NoError(s.store.Create(ctx, t1))
	s.Require().NoError(s.store.MarkStale(ctx, t1.ID, now, 5))

	t2 := s.newTask(tenantID, "SP-2", projectID)
	t2.Status = model.StatusTodo
	s.Require().NoError(s.store.Create(ctx, t2))
	s.Require().NoError(s.store.MarkStale(ctx, t2.ID, now, 20))

	// Non-stale task — must not appear.
	t3 := s.newTask(tenantID, "SP-3", projectID)
	t3.Status = model.StatusInProgress
	s.Require().NoError(s.store.Create(ctx, t3))

	tasks, err := s.store.FindStaleByProject(ctx, projectID)
	s.Require().NoError(err)
	s.Require().Len(tasks, 2)
	// Most stale first.
	s.Equal("SP-2", tasks[0].Key)
	s.Equal(20, tasks[0].DaysSinceLastChange)
	s.Equal("SP-1", tasks[1].Key)
	s.Equal(5, tasks[1].DaysSinceLastChange)
}

// TestFindStaleByProject_ExcludesOtherTenants verifies tenant isolation — stale
// tasks from tenant A must not appear in tenant B's query.
func (s *TaskStorageSuite) TestFindStaleByProject_ExcludesOtherTenants() {
	projectID := bson.NewObjectID()
	now := utc.Now()

	// Create stale task for tenant A.
	ctxA := tenantCtx("tenant-iso-stale-a")
	taskA := s.newTask("tenant-iso-stale-a", "ISO-1", projectID)
	taskA.Status = model.StatusInProgress
	s.Require().NoError(s.store.Create(ctxA, taskA))
	s.Require().NoError(s.store.MarkStale(ctxA, taskA.ID, now, 10))

	// Tenant B queries the same project — must get nothing.
	ctxB := tenantCtx("tenant-iso-stale-b")
	tasks, err := s.store.FindStaleByProject(ctxB, projectID)
	s.Require().NoError(err)
	s.Empty(tasks, "tenant B must not see tenant A's stale tasks")
}

// timePtr is a helper to create a *time.Time from a time.Time value.
func timePtr(t time.Time) *time.Time { return &t }
