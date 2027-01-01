// Package activities — update_planning_status.go provides a status tracking
// activity that updates the PlanningRun status in MongoDB and publishes
// corresponding events. Called between pipeline activities.
package activities

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/temporal"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent/model"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// UpdatePlanningStatusActivityName is the registered Temporal activity name.
const UpdatePlanningStatusActivityName = "agent.update-planning-status"

// UpdatePlanningStatusInput holds the parameters for status updates.
type UpdatePlanningStatusInput struct {
	PlanningRunID string               `json:"planningRunID"`
	Status        model.PlanningStatus `json:"status"`
	ErrorMessage  string               `json:"errorMessage,omitempty"`
	TenantID      string               `json:"tenantID"`
}

// updatePlanningStatus updates the run status and publishes events.
// Note: this activity is safe to retry but not truly idempotent — repeated
// calls update updatedAt and may re-publish events.
func (a *PlanningActivities) updatePlanningStatus(
	ctx context.Context, input UpdatePlanningStatusInput,
) error {
	// Activities run outside any HTTP request: put the workflow's tenant into
	// ctx so storage filters by it. An empty tenant would silently drop the
	// filter (mg.WithTenant), so refuse it, as the other activities do (HERO-348).
	if input.TenantID == "" {
		return temporal.NewNonRetryableApplicationError("missing tenant", "BadInput", nil)
	}
	ctx = tenant.Set(ctx, input.TenantID)

	runID, err := bson.ObjectIDFromHex(input.PlanningRunID)
	if err != nil {
		return fmt.Errorf("parse planning run ID: %w", err)
	}

	if input.ErrorMessage != "" {
		err = a.runStorage.UpdateStatusWithError(ctx, runID, input.Status, input.ErrorMessage)
	} else {
		err = a.runStorage.UpdateStatus(ctx, runID, input.Status)
	}
	if err != nil {
		return fmt.Errorf("update planning run status: %w", err)
	}

	// Publish event for status transitions.
	eventType := "agent.planning.status-changed"
	if input.Status == model.PlanningStatusFailed {
		eventType = "agent.analysis.failed"
	}

	a.publishEvent(ctx, eventType, input.TenantID, map[string]string{
		"planningRunID": input.PlanningRunID,
		"status":        string(input.Status),
	})

	logctx.L(ctx, a.log).Debug("planning status updated",
		zap.String("planningRunID", input.PlanningRunID),
		zap.String("status", string(input.Status)),
	)
	return nil
}

// publishEvent creates and publishes a domain event. Best-effort — failures
// are logged but don't fail the activity.
func (a *PlanningActivities) publishEvent(ctx context.Context, eventType, tenantID string, data any) {
	if a.publisher == nil {
		return
	}
	evt, err := eventmodel.NewEvent(eventType, tenantID, "planning-activities", data)
	if err != nil {
		logctx.L(ctx, a.log).Error("create event", zap.Error(err), zap.String("type", eventType))
		return
	}
	if err = a.publisher.Publish(ctx, evt); err != nil {
		logctx.L(ctx, a.log).Warn("failed to publish event", zap.Error(err), zap.String("type", eventType))
	}
}
