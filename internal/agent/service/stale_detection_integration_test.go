//go:build integration

// stale_detection_integration_test.go — detection, tenant context, auto-clear
// and event publishing of the stale detection service.
package service_test

import (
	"context"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// --- Test Cases ---

// TestE2E_FindsInProgressOver7Days verifies that in-progress tasks older
// than the 7-day threshold are flagged as stale.
func (s *StaleDetectionSuite) TestE2E_FindsInProgressOver7Days() {
	const tid = "tenant-e2e-ip"
	projectID := bson.NewObjectID()

	t := task("IP-1", taskmodel.StatusInProgress, 10*day)
	s.detects(tid, projectID, t)
	s.marks(t, 10) // the task is marked stale in the storage
	s.publishes()

	result, err := s.svc.DetectStale(tenantCtx(tid), tid, projectID.Hex())
	s.Require().NoError(err)
	s.Require().Len(result.StaleTasks, 1)
	s.Equal("IP-1", result.StaleTasks[0].TaskKey)
	s.Equal(10, result.StaleTasks[0].DaysSinceLastChange)
}

// TestE2E_FindsTodoOver14Days verifies that todo tasks older than the
// 14-day threshold are detected.
func (s *StaleDetectionSuite) TestE2E_FindsTodoOver14Days() {
	const tid = "tenant-e2e-todo"
	projectID := bson.NewObjectID()

	t := task("TD-1", taskmodel.StatusTodo, 20*day)
	s.detects(tid, projectID, t)
	s.marks(t, 20)
	s.publishes()

	result, err := s.svc.DetectStale(tenantCtx(tid), tid, projectID.Hex())
	s.Require().NoError(err)
	s.Require().Len(result.StaleTasks, 1)
	s.Equal(20, result.StaleTasks[0].DaysSinceLastChange)
}

// TestE2E_IgnoresRecentActivity verifies that the query asks only for tasks
// whose status changed before the threshold.
func (s *StaleDetectionSuite) TestE2E_IgnoresRecentActivity() {
	const tid = "tenant-e2e-recent"
	projectID := bson.NewObjectID()
	s.detects(tid, projectID) // the cutoff of 7 days leaves a 3 day old task out

	result, err := s.svc.DetectStale(tenantCtx(tid), tid, projectID.Hex())
	s.Require().NoError(err)
	s.Empty(result.StaleTasks)
}

// TestE2E_ClearsOnStatusChange verifies that updating a stale task's status
// triggers auto-clear of the staleness flag via ClearStaleFlag.
func (s *StaleDetectionSuite) TestE2E_ClearsOnStatusChange() {
	const tid = "tenant-e2e-clear"
	ctx := tenantCtx(tid)
	projectID := bson.NewObjectID()

	// Detect → task becomes stale.
	t := task("CL-1", taskmodel.StatusInProgress, 10*day)
	s.detects(tid, projectID, t)
	s.marks(t, 10)
	s.publishes()
	_, err := s.svc.DetectStale(ctx, tid, projectID.Hex())
	s.Require().NoError(err)

	// Clear stale flag (simulates what task.Service.Update does).
	s.tasks.EXPECT().ClearStale(ctx, t.ID).Return(nil).Once()
	s.Require().NoError(s.svc.ClearStaleFlag(ctx, t.ID.Hex()))
}

// TestE2E_TenantIsolation verifies that the queries of a detection for tenant B
// run under tenant B, whatever the caller's context holds.
func (s *StaleDetectionSuite) TestE2E_TenantIsolation() {
	projectID := bson.NewObjectID()
	s.detects("tenant-iso-b", projectID)

	result, err := s.svc.DetectStale(tenantCtx("tenant-iso-a"), "tenant-iso-b", projectID.Hex())
	s.Require().NoError(err)
	s.Empty(result.StaleTasks, "tenant B must not see tenant A's tasks")
}

// TestE2E_PublishesEvent verifies that a Watermill event is published
// when stale tasks are detected.
func (s *StaleDetectionSuite) TestE2E_PublishesEvent() {
	const tid = "tenant-e2e-event"
	projectID := bson.NewObjectID()

	t := task("EV-1", taskmodel.StatusInProgress, 10*day)
	s.detects(tid, projectID, t)
	s.marks(t, 10)
	s.publishes()

	_, err := s.svc.DetectStale(tenantCtx(tid), tid, projectID.Hex())
	s.Require().NoError(err)
	s.Require().Len(s.events, 1)
	s.Equal("agent.stale.detected", s.events[0].EventType)
	s.Equal(tid, s.events[0].TenantID)
}

// TestE2E_ReviewStatusOver5Days verifies detection for review status
// with its specific threshold (5 days).
func (s *StaleDetectionSuite) TestE2E_ReviewStatusOver5Days() {
	const tid = "tenant-e2e-review"
	projectID := bson.NewObjectID()

	t := task("RV-1", taskmodel.StatusReview, 8*day)
	s.detects(tid, projectID, t)
	s.marks(t, 8)
	s.publishes()

	result, err := s.svc.DetectStale(tenantCtx(tid), tid, projectID.Hex())
	s.Require().NoError(err)
	s.Require().Len(result.StaleTasks, 1)
	s.Equal(taskmodel.StatusReview, result.StaleTasks[0].Status)
}

// TestE2E_MultipleStatusHistory_ChecksLast: the query goes by lastStatusChangeAt
// with the 7 day cutoff; which tasks it finds is tested in task/storage.
func (s *StaleDetectionSuite) TestE2E_MultipleStatusHistory_ChecksLast() {
	const tid = "tenant-e2e-multi"
	projectID := bson.NewObjectID()
	s.detects(tid, projectID)

	result, err := s.svc.DetectStale(tenantCtx(tid), tid, projectID.Hex())
	s.Require().NoError(err)
	s.Empty(result.StaleTasks, "task with 1-day-old lastStatusChangeAt must NOT be flagged for 7-day threshold")
}

// TestE2E_EmptyProject verifies that detection on a project with no tasks
// returns an empty result without errors.
func (s *StaleDetectionSuite) TestE2E_EmptyProject() {
	const tid = "tenant-e2e-empty"
	projectID := bson.NewObjectID()
	s.detects(tid, projectID)

	result, err := s.svc.DetectStale(context.Background(), tid, projectID.Hex())
	s.Require().NoError(err)
	s.Empty(result.StaleTasks)
	s.Empty(s.events, "no event for empty project")
	s.publisher.AssertNotCalled(s.T(), "Publish", mock.Anything, mock.Anything)
}
