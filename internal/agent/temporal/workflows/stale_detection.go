// Package workflows provides Temporal workflow definitions for the agent domain.
package workflows

import (
	"fmt"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// StaleDetectionWorkflowName is the registered name for the stale detection cron workflow.
const StaleDetectionWorkflowName = "agent.stale-detection"

// DetectStaleAllProjectsActivityName is the registered name for the detection activity.
const DetectStaleAllProjectsActivityName = "agent.detect-stale-all-projects"

// StaleDetectionWorkflow runs daily via Temporal cron to detect stale tasks
// across all projects. Uses a fixed workflow ID to prevent duplicates on
// waiter restart.
type StaleDetectionWorkflow struct{}

// Register registers the workflow on a Temporal worker.
func (w *StaleDetectionWorkflow) Register(wr worker.Worker) {
	wr.RegisterWorkflowWithOptions(w.Execute, workflow.RegisterOptions{Name: StaleDetectionWorkflowName})
}

// Execute runs the stale detection as a single activity.
func (w *StaleDetectionWorkflow) Execute(ctx workflow.Context) error {
	logger := workflow.GetLogger(ctx)
	logger.Info("starting stale detection scan")

	opts := workflow.ActivityOptions{
		StartToCloseTimeout: 5 * time.Minute,
		HeartbeatTimeout:    30 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    30 * time.Second,
			BackoffCoefficient: 2.0,
			MaximumAttempts:    3,
		},
	}
	actCtx := workflow.WithActivityOptions(ctx, opts)

	var totalStale int
	if err := workflow.ExecuteActivity(actCtx, DetectStaleAllProjectsActivityName).Get(ctx, &totalStale); err != nil {
		return fmt.Errorf("detect stale all projects: %w", err)
	}

	logger.Info("stale detection complete", "totalStale", totalStale)
	return nil
}
