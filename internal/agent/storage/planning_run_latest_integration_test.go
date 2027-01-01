//go:build integration

package storage_test

import (
	"context"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/agent/storage"
	"iamhero.dev/pkg/tenant"
)

// A queued run is active for its tenant only; another one can start its own.
func (s *PlanningRunStorageSuite) TestFindActiveByTaskID_QueuedRunPerTenant() {
	ctxA := tenant.Set(context.Background(), "tenant-queued-a")
	ctxB := tenant.Set(context.Background(), "tenant-queued-b")
	first := s.newRun("tenant-queued-a")
	s.Require().NoError(s.store.Create(ctxA, first))

	found, err := s.store.FindActiveByTaskID(ctxA, s.taskID)
	s.Require().NoError(err)
	s.Equal(first.ID, found.ID)
	_, err = s.store.FindActiveByTaskID(ctxB, s.taskID)
	s.Require().ErrorIs(err, agent.ErrPlanningRunNotFound)

	second := s.newRun("tenant-queued-b")
	s.Require().NoError(s.store.Create(ctxB, second))
	found, err = s.store.FindActiveByTaskID(ctxB, s.taskID)
	s.Require().NoError(err)
	s.Equal(second.ID, found.ID)
}

func (s *PlanningRunStorageSuite) TestFindLatestByTaskID_ReturnsTheNewest() {
	ctx := tenant.Set(context.Background(), "tenant-newest")
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	store := storage.NewPlanningRunMongoStorage(s.ses, zap.NewNop())
	var newest *model.PlanningRun
	for _, hour := range []int{1, 3, 2} {
		store.SetTimeFn(func() time.Time { return at.Add(time.Duration(hour) * time.Hour) })
		run := s.newRun("tenant-newest")
		run.Status = model.PlanningStatusFailed
		s.Require().NoError(store.Create(ctx, run))
		if hour == 3 {
			newest = run
		}
	}

	found, err := store.FindLatestByTaskID(ctx, s.taskID)
	s.Require().NoError(err)
	s.Equal(newest.ID, found.ID)
	_, err = store.FindLatestByTaskID(tenant.Set(context.Background(), "tenant-nobody"), s.taskID)
	s.ErrorIs(err, agent.ErrPlanningRunNotFound)
}
