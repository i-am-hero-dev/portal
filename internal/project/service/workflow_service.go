package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// UpdateWorkflow replaces a project's status workflow. It validates the workflow,
// checks that no existing tasks use statuses being removed, and persists the change.
func (s *ProjectService) UpdateWorkflow(ctx context.Context, projectID string, workflow *taskmodel.StatusWorkflow) error {
	if err := workflow.Validate(); err != nil {
		return fmt.Errorf("invalid workflow: %w", err)
	}

	oid, err := bson.ObjectIDFromHex(projectID)
	if err != nil {
		return project.ErrProjectNotFound
	}

	p, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return fmt.Errorf("find project for workflow update: %w", err)
	}

	// Build a set of new statuses for quick lookup.
	newStatuses := make(map[string]bool, len(workflow.Statuses))
	for _, st := range workflow.Statuses {
		newStatuses[st] = true
	}

	// Check that no tasks use statuses being removed.
	if s.taskStorage != nil {
		tasks, taskErr := s.taskStorage.FindByProjectID(ctx, oid)
		if taskErr != nil {
			return fmt.Errorf("list tasks for workflow validation: %w", taskErr)
		}
		for _, t := range tasks {
			if !newStatuses[t.Status] {
				return project.ErrStatusInUse
			}
		}
	}

	p.Settings.StatusWorkflow = workflow

	if err := s.storage.Update(ctx, p); err != nil {
		return fmt.Errorf("update project workflow: %w", err)
	}

	tenantID := tenant.MustGet(ctx)
	s.publishEvent(ctx, "project.workflow.updated", tenantID, p)
	s.log.Info("project workflow updated",
		zap.String("projectID", projectID),
		zap.String("tenantID", tenantID),
	)
	return nil
}
