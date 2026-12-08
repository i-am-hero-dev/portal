//go:build integration

// stale_detection_integration_test.go — end-to-end integration tests for the
// stale detection service using real MongoDB via dockertest. Verifies detection,
// tenant isolation, auto-clear, snooze, and event publishing against real data.
package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/agent/service"
	eventmodel "iamhero.dev/internal/event/model"
	projectstorage "iamhero.dev/internal/project/storage"
	taskmodel "iamhero.dev/internal/task/model"
	taskstorage "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// StaleDetectionSuite runs integration tests for StaleDetectionServiceImpl
// against real MongoDB. Uses dockertest for the container lifecycle.
type StaleDetectionSuite struct {
	suite.Suite
	container *dockermongo.Container
	ses       *mg.Session
	taskStore *taskstorage.MongoStorage
	projStore *projectstorage.MongoStorage
	actionSvc *fakeActionSvc
	publisher *fakePublisher
	svc       *service.StaleDetectionServiceImpl
}

func (s *StaleDetectionSuite) SetupSuite() {
	c, err := dockermongo.Start()
	s.Require().NoError(err)
	s.container = c

	ses := mg.NewSessionBuilder(c.URI, "test_stale_detection")
	s.Require().NoError(ses.Connect(context.Background()))
	s.ses = ses

	s.taskStore = taskstorage.NewMongoStorage(ses, zap.NewNop())
	s.Require().NoError(s.taskStore.EnsureIndexes(context.Background()))
	s.Require().NoError(s.taskStore.EnsureRecoveryIndexes(context.Background()))

	s.projStore = projectstorage.NewMongoStorage(ses, zap.NewNop())
	s.Require().NoError(s.projStore.EnsureIndexes(context.Background()))
}

func (s *StaleDetectionSuite) SetupTest() {
	s.actionSvc = &fakeActionSvc{}
	s.publisher = &fakePublisher{}
	s.svc = service.NewStaleDetectionService(service.StaleDetectionConfig{
		TaskStorage:    s.taskStore,
		ProjectStorage: s.projStore,
		ActionService:  s.actionSvc,
		Publisher:      s.publisher,
		Logger:         zap.NewNop(),
	})
}

func (s *StaleDetectionSuite) TearDownTest() {
	ctx := context.Background()
	_, _ = s.ses.Collection("tasks").DeleteMany(ctx, bson.D{})
	_, _ = s.ses.Collection("task_counters").DeleteMany(ctx, bson.D{})
	_, _ = s.ses.Collection("projects").DeleteMany(ctx, bson.D{})
}

func (s *StaleDetectionSuite) TearDownSuite() {
	if s.ses != nil {
		_ = s.ses.Client().Disconnect(context.Background())
	}
	if s.container != nil {
		_ = s.container.Stop()
	}
}

func TestStaleDetectionSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	suite.Run(t, new(StaleDetectionSuite))
}

// --- Test Cases ---

// TestE2E_FindsInProgressOver7Days verifies that in-progress tasks older
// than the 7-day threshold are flagged as stale.
func (s *StaleDetectionSuite) TestE2E_FindsInProgressOver7Days() {
	const tid = "tenant-e2e-ip"
	ctx := tenantCtx(tid)
	projectID := bson.NewObjectID()

	t := s.createTask(ctx, tid, "IP-1", projectID, taskmodel.StatusInProgress)
	s.setLastStatusChangeAt(ctx, t.ID, utc.Now().Add(-10*24*time.Hour))

	result, err := s.svc.DetectStale(ctx, tid, projectID.Hex())
	s.Require().NoError(err)
	s.Require().Len(result.StaleTasks, 1)
	s.Equal("IP-1", result.StaleTasks[0].TaskKey)
	s.Equal(10, result.StaleTasks[0].DaysSinceLastChange)

	// Verify the task was actually marked stale in DB.
	loaded, err := s.taskStore.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.True(loaded.IsStale())
}

// TestE2E_FindsTodoOver14Days verifies that todo tasks older than the
// 14-day threshold are detected.
func (s *StaleDetectionSuite) TestE2E_FindsTodoOver14Days() {
	const tid = "tenant-e2e-todo"
	ctx := tenantCtx(tid)
	projectID := bson.NewObjectID()

	t := s.createTask(ctx, tid, "TD-1", projectID, taskmodel.StatusTodo)
	s.setLastStatusChangeAt(ctx, t.ID, utc.Now().Add(-20*24*time.Hour))

	result, err := s.svc.DetectStale(ctx, tid, projectID.Hex())
	s.Require().NoError(err)
	s.Require().Len(result.StaleTasks, 1)
	s.Equal(20, result.StaleTasks[0].DaysSinceLastChange)
}

// TestE2E_IgnoresRecentActivity verifies that tasks with recent status
// changes are NOT flagged as stale.
func (s *StaleDetectionSuite) TestE2E_IgnoresRecentActivity() {
	const tid = "tenant-e2e-recent"
	ctx := tenantCtx(tid)
	projectID := bson.NewObjectID()

	t := s.createTask(ctx, tid, "RC-1", projectID, taskmodel.StatusInProgress)
	s.setLastStatusChangeAt(ctx, t.ID, utc.Now().Add(-3*24*time.Hour))

	result, err := s.svc.DetectStale(ctx, tid, projectID.Hex())
	s.Require().NoError(err)
	s.Empty(result.StaleTasks)
}

// TestE2E_ClearsOnStatusChange verifies that updating a stale task's status
// triggers auto-clear of the staleness flag via ClearStaleFlag.
func (s *StaleDetectionSuite) TestE2E_ClearsOnStatusChange() {
	const tid = "tenant-e2e-clear"
	ctx := tenantCtx(tid)
	projectID := bson.NewObjectID()

	t := s.createTask(ctx, tid, "CL-1", projectID, taskmodel.StatusInProgress)
	s.setLastStatusChangeAt(ctx, t.ID, utc.Now().Add(-10*24*time.Hour))

	// Detect → task becomes stale.
	_, err := s.svc.DetectStale(ctx, tid, projectID.Hex())
	s.Require().NoError(err)

	loaded, err := s.taskStore.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.True(loaded.IsStale())

	// Clear stale flag (simulates what task.Service.Update does).
	s.Require().NoError(s.svc.ClearStaleFlag(ctx, t.ID.Hex()))

	loaded, err = s.taskStore.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.False(loaded.IsStale(), "stale flag must be cleared")
}

// TestE2E_TenantIsolation verifies that stale detection scoped to tenant B
// does NOT see tenant A's stale tasks.
func (s *StaleDetectionSuite) TestE2E_TenantIsolation() {
	projectID := bson.NewObjectID()

	// Create stale task for tenant A.
	ctxA := tenantCtx("tenant-iso-a")
	tA := s.createTask(ctxA, "tenant-iso-a", "ISO-1", projectID, taskmodel.StatusInProgress)
	s.setLastStatusChangeAt(ctxA, tA.ID, utc.Now().Add(-10*24*time.Hour))

	// Detect scoped to tenant B — must find nothing.
	result, err := s.svc.DetectStale(context.Background(), "tenant-iso-b", projectID.Hex())
	s.Require().NoError(err)
	s.Empty(result.StaleTasks, "tenant B must not see tenant A's tasks")
}

// TestE2E_PublishesEvent verifies that a Watermill event is published
// when stale tasks are detected.
func (s *StaleDetectionSuite) TestE2E_PublishesEvent() {
	const tid = "tenant-e2e-event"
	ctx := tenantCtx(tid)
	projectID := bson.NewObjectID()

	t := s.createTask(ctx, tid, "EV-1", projectID, taskmodel.StatusInProgress)
	s.setLastStatusChangeAt(ctx, t.ID, utc.Now().Add(-10*24*time.Hour))

	_, err := s.svc.DetectStale(ctx, tid, projectID.Hex())
	s.Require().NoError(err)
	s.Require().Len(s.publisher.events, 1)
	s.Equal("agent.stale.detected", s.publisher.events[0].EventType)
	s.Equal(tid, s.publisher.events[0].TenantID)
}

// TestE2E_ReviewStatusOver5Days verifies detection for review status
// with its specific threshold (5 days).
func (s *StaleDetectionSuite) TestE2E_ReviewStatusOver5Days() {
	const tid = "tenant-e2e-review"
	ctx := tenantCtx(tid)
	projectID := bson.NewObjectID()

	t := s.createTask(ctx, tid, "RV-1", projectID, taskmodel.StatusReview)
	s.setLastStatusChangeAt(ctx, t.ID, utc.Now().Add(-8*24*time.Hour))

	result, err := s.svc.DetectStale(ctx, tid, projectID.Hex())
	s.Require().NoError(err)
	s.Require().Len(result.StaleTasks, 1)
	s.Equal(taskmodel.StatusReview, result.StaleTasks[0].Status)
}

// TestE2E_MultipleStatusHistory_ChecksLast is Murat's critical test.
// A task with multiple StatusHistory entries must be evaluated by
// lastStatusChangeAt (denormalized), not any arbitrary history entry.
func (s *StaleDetectionSuite) TestE2E_MultipleStatusHistory_ChecksLast() {
	const tid = "tenant-e2e-multi"
	ctx := tenantCtx(tid)
	projectID := bson.NewObjectID()
	now := utc.Now()

	t := s.createTask(ctx, tid, "MH-1", projectID, taskmodel.StatusInProgress)
	// Add StatusHistory with old entries but recent lastStatusChangeAt.
	t.StatusHistory = []taskmodel.StatusChange{
		{From: taskmodel.StatusTodo, To: taskmodel.StatusInProgress, ChangedAt: now.Add(-30 * 24 * time.Hour)},
		{From: taskmodel.StatusInProgress, To: taskmodel.StatusReview, ChangedAt: now.Add(-2 * 24 * time.Hour)},
		{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ChangedAt: now.Add(-1 * 24 * time.Hour)},
	}
	lastChange := now.Add(-1 * 24 * time.Hour)
	t.LastStatusChangeAt = &lastChange
	s.Require().NoError(s.taskStore.Update(ctx, t))

	result, err := s.svc.DetectStale(ctx, tid, projectID.Hex())
	s.Require().NoError(err)
	s.Empty(result.StaleTasks, "task with 1-day-old lastStatusChangeAt must NOT be flagged for 7-day threshold")
}

// TestE2E_Snooze_PreventsReDetection verifies that snoozing a stale task
// prevents immediate re-detection by adding a synthetic StatusHistory entry.
func (s *StaleDetectionSuite) TestE2E_Snooze_PreventsReDetection() {
	const tid = "tenant-e2e-snooze"
	ctx := tenantCtx(tid)
	projectID := bson.NewObjectID()

	t := s.createTask(ctx, tid, "SN-1", projectID, taskmodel.StatusInProgress)
	s.setLastStatusChangeAt(ctx, t.ID, utc.Now().Add(-10*24*time.Hour))

	// First detection — flags task as stale.
	_, err := s.svc.DetectStale(ctx, tid, projectID.Hex())
	s.Require().NoError(err)
	loaded, err := s.taskStore.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.True(loaded.IsStale())

	// Snooze — clears flag + adds synthetic StatusHistory entry.
	s.Require().NoError(s.svc.SnoozeTask(ctx, t.ID.Hex()))

	loaded, err = s.taskStore.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.False(loaded.IsStale(), "snooze must clear stale flag")
	s.Require().NotNil(loaded.LastStatusChangeAt)

	// Reset publisher events to check second detection.
	s.publisher.events = nil

	// Re-detect — task must NOT be re-flagged (lastStatusChangeAt is now recent).
	result, err := s.svc.DetectStale(ctx, tid, projectID.Hex())
	s.Require().NoError(err)
	s.Empty(result.StaleTasks, "snoozed task must not be re-flagged")
}

// TestE2E_EmptyProject verifies that detection on a project with no tasks
// returns an empty result without errors.
func (s *StaleDetectionSuite) TestE2E_EmptyProject() {
	const tid = "tenant-e2e-empty"
	projectID := bson.NewObjectID()

	result, err := s.svc.DetectStale(context.Background(), tid, projectID.Hex())
	s.Require().NoError(err)
	s.Empty(result.StaleTasks)
	s.Empty(s.publisher.events, "no event for empty project")
}

// TestE2E_MarkStaleIdempotent verifies that running detection twice on the
// same stale task updates daysSinceLastChange without duplicate events.
func (s *StaleDetectionSuite) TestE2E_MarkStaleIdempotent() {
	const tid = "tenant-e2e-idem"
	ctx := tenantCtx(tid)
	projectID := bson.NewObjectID()

	t := s.createTask(ctx, tid, "ID-1", projectID, taskmodel.StatusInProgress)
	s.setLastStatusChangeAt(ctx, t.ID, utc.Now().Add(-10*24*time.Hour))

	// First detection.
	r1, err := s.svc.DetectStale(ctx, tid, projectID.Hex())
	s.Require().NoError(err)
	s.Require().Len(r1.StaleTasks, 1)

	// MarkStale sets updatedAt to now, which triggers the 5-minute recent activity
	// grace check. Reset updatedAt to an old timestamp so the second run finds it.
	s.setUpdatedAt(ctx, t.ID, utc.Now().Add(-10*24*time.Hour))

	// Second detection — should still work without error.
	r2, err := s.svc.DetectStale(ctx, tid, projectID.Hex())
	s.Require().NoError(err)
	s.Require().Len(r2.StaleTasks, 1)

	// Two events total (one per detection run).
	s.Len(s.publisher.events, 2)
}

// --- Helpers ---

func tenantCtx(tenantID string) context.Context {
	return tenant.Set(context.Background(), tenantID)
}

// createTask inserts a task into real MongoDB and returns it.
func (s *StaleDetectionSuite) createTask(
	ctx context.Context, tid, key string, projectID bson.ObjectID, status string,
) *taskmodel.Task {
	t := &taskmodel.Task{
		TenantID:  tid,
		ProjectID: projectID,
		Key:       key,
		Number:    1,
		Title:     "Task " + key,
		Status:    status,
		Type:      taskmodel.TypeChore,
		Priority:  taskmodel.PriorityMedium,
	}
	s.Require().NoError(s.taskStore.Create(ctx, t))
	return t
}

// setLastStatusChangeAt directly updates lastStatusChangeAt in the DB and also
// sets updatedAt to an old timestamp so the task is not skipped by the recent
// activity grace check (5 min).
func (s *StaleDetectionSuite) setLastStatusChangeAt(ctx context.Context, taskID bson.ObjectID, at time.Time) {
	filter := bson.D{{Key: "_id", Value: taskID}}
	update := bson.D{{Key: "$set", Value: bson.D{
		{Key: "lastStatusChangeAt", Value: at},
		{Key: "updatedAt", Value: at},
	}}}
	_, err := s.ses.Collection("tasks").UpdateOne(ctx, filter, update)
	s.Require().NoError(err)
}

// setUpdatedAt directly updates the updatedAt field. Used to bypass the
// 5-minute recent activity grace check after MarkStale updates updatedAt.
func (s *StaleDetectionSuite) setUpdatedAt(ctx context.Context, taskID bson.ObjectID, at time.Time) {
	filter := bson.D{{Key: "_id", Value: taskID}}
	update := bson.D{{Key: "$set", Value: bson.D{
		{Key: "updatedAt", Value: at},
	}}}
	_, err := s.ses.Collection("tasks").UpdateOne(ctx, filter, update)
	s.Require().NoError(err)
}

// --- Fake dependencies (agent.Service, event.Publisher) ---

// fakeActionSvc implements agent.Service for integration tests.
type fakeActionSvc struct {
	started   []*agent.StartInput
	completed []*agent.CompleteInput
}

func (f *fakeActionSvc) StartAction(_ context.Context, in *agent.StartInput) (*model.AgentAction, error) {
	f.started = append(f.started, in)
	return &model.AgentAction{ID: bson.NewObjectID()}, nil
}

func (f *fakeActionSvc) CompleteAction(_ context.Context, in *agent.CompleteInput) (*model.AgentAction, error) {
	f.completed = append(f.completed, in)
	return &model.AgentAction{}, nil
}

func (f *fakeActionSvc) RecordDecision(context.Context, *agent.DecisionInput) (*model.AgentAction, error) {
	return nil, nil
}

func (f *fakeActionSvc) GetMetrics(context.Context, string) (*model.ActionMetrics, error) {
	return nil, nil
}

// fakePublisher implements event.Publisher and records published events.
type fakePublisher struct {
	events []*eventmodel.Event
}

func (f *fakePublisher) Publish(_ context.Context, evt *eventmodel.Event) error {
	f.events = append(f.events, evt)
	return nil
}

func (f *fakePublisher) Close() error { return nil }
