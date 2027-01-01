// Package service — stale_detect.go contains the core detection and scan logic
// for stale task detection. Extracted from stale_detection.go to keep files
// under the 255-line limit.
package service

import (
	"context"
	"fmt"
	"math"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	eventmodel "iamhero.dev/internal/event/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// DetectStale scans one project for stale tasks across all non-done statuses.
// Records an AgentAction and publishes an event when stale tasks are found.
// Injects tenantID into context so task storage queries (which use MustWithTenant)
// work correctly when called from Temporal activities that have no HTTP session.
func (s *StaleDetectionServiceImpl) DetectStale(ctx context.Context, tenantID, projectID string) (*model.StaleDetectionResult, error) {
	projOID, err := bson.ObjectIDFromHex(projectID)
	if err != nil {
		return nil, fmt.Errorf("invalid project ID: %w", err)
	}

	// Inject tenantID into context for task storage queries. Required because
	// this method is called from Temporal activities (no HTTP session) but task
	// storage uses mg.MustWithTenant which reads tenant from context.
	if tenantID == "" {
		// An empty tenant would drop the tenant filter in storage (HERO-264).
		return nil, errx.Validation("tenantID is required")
	}
	ctx = tenant.Set(ctx, tenantID)

	// Start agent action for tracking.
	action, err := s.actionSvc.StartAction(ctx, &agent.StartInput{
		TenantID:    tenantID,
		ProjectID:   projectID,
		ActionType:  model.ActionStaleDetection,
		AgentName:   "stale-detector",
		TriggerType: "scheduled",
	})
	if err != nil {
		return nil, fmt.Errorf("start stale detection action: %w", err)
	}

	result := &model.StaleDetectionResult{
		TenantID:   tenantID,
		ProjectID:  projOID,
		DetectedAt: utc.Now(),
		ActionID:   action.ID,
	}

	// Scan each non-done status for stale tasks.
	statuses := []string{taskmodel.StatusTodo, taskmodel.StatusInProgress, taskmodel.StatusReview}
	now := utc.Now()

	for _, status := range statuses {
		threshold := s.thresholds.ThresholdForStatus(status)
		if threshold == 0 {
			continue
		}
		cutoff := now.Add(-time.Duration(threshold) * 24 * time.Hour)

		tasks, findErr := s.taskStorage.FindStaleByStatus(ctx, projOID, status, cutoff)
		if findErr != nil {
			logctx.L(ctx, s.log).Error("find stale tasks", zap.Error(findErr), zap.String("status", status))
			continue
		}

		for _, t := range tasks {
			// Skip tasks updated in last 5 minutes to avoid race with concurrent activity.
			if t.UpdatedAt.After(now.Add(-recentActivityGrace)) {
				continue
			}

			days := daysBetween(t.LastStatusChangeAt, now)
			if markErr := s.taskStorage.MarkStale(ctx, t.ID, now, days); markErr != nil {
				logctx.L(ctx, s.log).Error("mark task stale", zap.Error(markErr), zap.String("key", t.Key))
				continue
			}

			result.StaleTasks = append(result.StaleTasks, model.StaleTaskInfo{
				TaskID:              t.ID,
				TaskKey:             t.Key,
				Title:               t.Title,
				Status:              t.Status,
				DaysSinceLastChange: days,
				LastChangeAt:        safeTime(t.LastStatusChangeAt),
			})
		}
	}

	// Complete action.
	summary := fmt.Sprintf("Found %d stale tasks", len(result.StaleTasks))
	if _, compErr := s.actionSvc.CompleteAction(ctx, &agent.CompleteInput{
		TenantID: tenantID,
		ID:       action.ID.Hex(),
		Status:   model.StatusSuccess,
		Summary:  summary,
	}); compErr != nil {
		logctx.L(ctx, s.log).Error("complete stale detection action", zap.Error(compErr))
	}

	// Publish event when stale tasks are found.
	if len(result.StaleTasks) > 0 {
		s.publishStaleEvent(ctx, tenantID, result)
	}

	logctx.L(ctx, s.log).Info("stale detection complete",
		zap.String("projectID", projectID),
		zap.Int("staleCount", len(result.StaleTasks)),
	)
	return result, nil
}

// DetectStaleAllProjects scans all active projects sequentially.
func (s *StaleDetectionServiceImpl) DetectStaleAllProjects(ctx context.Context) ([]model.StaleDetectionResult, error) {
	projects, err := s.projectStorage.ListAllProjects(ctx)
	if err != nil {
		return nil, fmt.Errorf("list all projects: %w", err)
	}

	var results []model.StaleDetectionResult
	for _, p := range projects {
		result, detectErr := s.DetectStale(ctx, p.TenantID, p.ID.Hex())
		if detectErr != nil {
			logctx.L(ctx, s.log).Error("stale detection failed for project",
				zap.String("projectID", p.ID.Hex()),
				zap.Error(detectErr),
			)
			continue
		}
		results = append(results, *result)
	}

	return results, nil
}

// publishStaleEvent publishes an agent.stale.detected event.
func (s *StaleDetectionServiceImpl) publishStaleEvent(ctx context.Context, tenantID string, result *model.StaleDetectionResult) {
	keys := make([]string, 0, len(result.StaleTasks))
	for _, st := range result.StaleTasks {
		keys = append(keys, st.TaskKey)
	}

	evt, err := eventmodel.NewEvent("agent.stale.detected", tenantID, "stale-detector", map[string]any{
		"projectID": result.ProjectID.Hex(),
		"taskKeys":  keys,
		"count":     len(result.StaleTasks),
	})
	if err != nil {
		logctx.L(ctx, s.log).Error("create stale event", zap.Error(err))
		return
	}
	if pubErr := s.publisher.Publish(ctx, evt); pubErr != nil {
		logctx.L(ctx, s.log).Warn("publish stale event", zap.Error(pubErr))
	}
}

// daysBetween returns the number of days between a time pointer and now.
func daysBetween(t *time.Time, now time.Time) int {
	if t == nil {
		return 0
	}
	return int(math.Floor(now.Sub(*t).Hours() / 24))
}

// safeTime returns the time value or zero time if nil.
func safeTime(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}
