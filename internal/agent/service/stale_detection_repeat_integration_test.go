//go:build integration

package service_test

import (
	"context"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// TestE2E_Snooze_PreventsReDetection verifies that snoozing a stale task
// moves lastStatusChangeAt past the cutoff by a synthetic StatusHistory entry.
func (s *StaleDetectionSuite) TestE2E_Snooze_PreventsReDetection() {
	const tid = "tenant-e2e-snooze"
	ctx := tenantCtx(tid)
	projectID := bson.NewObjectID()

	// First detection — flags task as stale.
	t := task("SN-1", taskmodel.StatusInProgress, 10*day)
	s.detects(tid, projectID, t)
	s.marks(t, 10)
	s.publishes()
	_, err := s.svc.DetectStale(ctx, tid, projectID.Hex())
	s.Require().NoError(err)

	// Snooze — clears flag + adds synthetic StatusHistory entry.
	flagged := *t
	now := utc.Now()
	flagged.StaleAt = &now
	s.tasks.EXPECT().FindByID(ctx, t.ID).Return(&flagged, nil).Once()
	cleared := *t
	s.tasks.EXPECT().ClearStale(ctx, t.ID).Run(func(context.Context, bson.ObjectID) {
		s.tasks.EXPECT().FindByID(ctx, t.ID).Return(&cleared, nil).Once()
	}).Return(nil).Once()
	var written *taskmodel.Task
	s.tasks.EXPECT().Update(ctx, mock.Anything).Run(func(_ context.Context, w *taskmodel.Task) { written = w }).Return(nil).Once()
	s.Require().NoError(s.svc.SnoozeTask(ctx, t.ID.Hex()))

	s.Require().NotNil(written)
	s.False(written.IsStale(), "snooze must clear stale flag")
	s.Require().NotNil(written.LastStatusChangeAt)
	s.True(written.LastStatusChangeAt.After(utc.Now().Add(-7*day)), "snoozed task must not be re-flagged")
	s.Require().NotEmpty(written.StatusHistory)
	s.Equal("snoozed", written.StatusHistory[len(written.StatusHistory)-1].Reason)

	// The next detection asks with the same cutoff, which the written date is past.
	s.detects(tid, projectID)
	result, err := s.svc.DetectStale(ctx, tid, projectID.Hex())
	s.Require().NoError(err)
	s.Empty(result.StaleTasks, "snoozed task must not be re-flagged")
	s.Len(s.events, 1)
}

// TestE2E_MarkStaleIdempotent verifies that running detection twice on the
// same stale task marks it again, one event per run.
func (s *StaleDetectionSuite) TestE2E_MarkStaleIdempotent() {
	const tid = "tenant-e2e-idem"
	ctx := tenantCtx(tid)
	projectID := bson.NewObjectID()

	t := task("ID-1", taskmodel.StatusInProgress, 10*day)
	// The second run reads the task as the first one left it: marked. Its last write is
	// old again, past the 5 minute grace.
	marked, at := *t, utc.Now()
	marked.StaleAt, marked.DaysSinceLastChange = &at, 10
	for _, read := range []*taskmodel.Task{t, &marked} {
		s.detects(tid, projectID, read)
		s.marks(read, 10)
		s.publishes()
		result, err := s.svc.DetectStale(ctx, tid, projectID.Hex())
		s.Require().NoError(err)
		s.Require().Len(result.StaleTasks, 1)
	}

	// Two events total (one per detection run).
	s.Len(s.events, 2)
}
