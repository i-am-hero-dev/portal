// Package activities provides Temporal activity implementations for the agent domain.
package activities

import (
	"context"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/temporal/workflows"
	"iamhero.dev/pkg/logctx"
)

// StaleDetectionActivities wraps the StaleDetectionService for Temporal activities.
type StaleDetectionActivities struct {
	svc agent.StaleDetectionService
	log *zap.Logger
}

// NewStaleDetectionActivities creates new stale detection activities.
func NewStaleDetectionActivities(svc agent.StaleDetectionService, log *zap.Logger) *StaleDetectionActivities {
	return &StaleDetectionActivities{svc: svc, log: log}
}

// Register registers the activities on a Temporal worker.
func (a *StaleDetectionActivities) Register(w worker.Worker) {
	w.RegisterActivityWithOptions(a.DetectStaleAllProjects, activity.RegisterOptions{
		Name: workflows.DetectStaleAllProjectsActivityName,
	})
}

// DetectStaleAllProjects scans all projects for stale tasks. Returns the total
// count of stale tasks detected. Uses mg.WithTenant (not MustWithTenant) since
// activities have no HTTP session.
func (a *StaleDetectionActivities) DetectStaleAllProjects(ctx context.Context) (int, error) {
	results, err := a.svc.DetectStaleAllProjects(ctx)
	if err != nil {
		return 0, err
	}

	total := 0
	for _, r := range results {
		total += len(r.StaleTasks)
	}

	logctx.L(ctx, a.log).Info("stale detection activity complete", zap.Int("totalStale", total))
	return total, nil
}
