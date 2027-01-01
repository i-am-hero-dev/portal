// Package activities — publish_failure_event.go publishes an
// agent.analysis.failed event when a planning workflow fails after all
// retries. Best-effort — failures here don't block the workflow error path.
package activities

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/logctx"
)

// PublishFailureEventActivityName is the registered Temporal activity name.
const PublishFailureEventActivityName = "agent.publish-failure-event"

// PublishFailureInput holds the parameters for failure event publishing.
type PublishFailureInput struct {
	TenantID      string `json:"tenantID"`
	ProjectID     string `json:"projectID"`
	TaskID        string `json:"taskID"`
	PlanningRunID string `json:"planningRunID"`
	ErrorMessage  string `json:"errorMessage"`
	FailedStep    string `json:"failedStep"`
}

// publishFailureEvent publishes an agent.analysis.failed event.
func (a *PlanningActivities) publishFailureEvent(
	ctx context.Context, input PublishFailureInput,
) error {
	if a.publisher == nil {
		logctx.L(ctx, a.log).Debug("publisher not configured, skipping failure event")
		return nil
	}

	evt, err := eventmodel.NewEvent("agent.analysis.failed", input.TenantID, "planning-workflow", map[string]string{
		"taskID":        input.TaskID,
		"projectID":     input.ProjectID,
		"planningRunID": input.PlanningRunID,
		"errorMessage":  input.ErrorMessage,
		"failedStep":    input.FailedStep,
	})
	if err != nil {
		return fmt.Errorf("create failure event: %w", err)
	}

	if err = a.publisher.Publish(ctx, evt); err != nil {
		logctx.L(ctx, a.log).Warn("failed to publish failure event", zap.Error(err))
		return fmt.Errorf("publish failure event: %w", err)
	}

	logctx.L(ctx, a.log).Info("failure event published",
		zap.String("planningRunID", input.PlanningRunID),
		zap.String("failedStep", input.FailedStep),
	)
	return nil
}
