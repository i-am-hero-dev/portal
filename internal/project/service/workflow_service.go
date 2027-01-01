package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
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

	if err := s.checkRemovedStatuses(ctx, p, workflow); err != nil {
		return err
	}

	before := *p
	p.Settings.StatusWorkflow = workflow

	if err := s.storage.Update(ctx, &before, p); err != nil {
		return fmt.Errorf("update project workflow: %w", err)
	}

	tenantID := tenant.MustGet(ctx)
	s.publishEvent(ctx, "project.workflow.updated", tenantID, p)
	logctx.L(ctx, s.log).Info("project workflow updated",
		zap.String("projectID", projectID),
		zap.String("tenantID", tenantID),
	)
	return nil
}

// checkRemovedStatuses refuses a workflow without a status that tasks of the
// project still have, subtasks too. A task with a status that the workflow in
// force does not have either stops nothing: this change does not remove it.
func (s *ProjectService) checkRemovedStatuses(ctx context.Context, p *model.Project, next *taskmodel.StatusWorkflow) error {
	if s.taskStorage == nil {
		return nil
	}
	now := p.Settings.StatusWorkflow
	if now == nil {
		now = taskmodel.DefaultWorkflow()
	}
	var removed []string
	for _, st := range now.Statuses {
		if !next.HasStatus(st) && !taskmodel.OutsideWorkflow(st) {
			removed = append(removed, st)
		}
	}
	if len(removed) == 0 {
		return nil
	}
	counter, ok := s.taskStorage.(task.StatusCounter)
	if !ok {
		return errors.New("this task storage cannot count tasks by status")
	}
	counts, err := counter.CountWorkStatuses(ctx, p.ID)
	if err != nil {
		return fmt.Errorf("count tasks for workflow validation: %w", err)
	}
	var used []string
	for _, st := range removed {
		switch n := counts[st]; {
		case n == 1:
			used = append(used, st+" (1 task)")
		case n > 1:
			used = append(used, fmt.Sprintf("%s (%d tasks)", st, n))
		}
	}
	if len(used) > 0 {
		return project.ErrStatusInUse.Wrap(errors.New(strings.Join(used, ", ")))
	}
	return nil
}
