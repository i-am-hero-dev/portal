// Package service provides task business logic.
package service

import (
	"context"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/audit"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

var _ task.Service = (*TaskService)(nil)

// TaskService implements task.Service.
type TaskService struct {
	storage        task.Storage
	projectStorage project.Storage
	publisher      event.Publisher
	auditSvc       audit.Service
	log            *zap.Logger
	descHistory    task.DescriptionHistoryStorage // optional
	watcher        task.Watcher                   // optional
	tagChecker     task.TagChecker                // optional, set by the hub
	prodChecks     task.ProdCheckStarter          // optional, set by the hub (HERO-145)
}

// Create validates input, looks up the project key, generates an atomic task number,
// and creates a new task with a JIRA-like key (e.g., HERO-1).
func (s *TaskService) Create(ctx context.Context, input *task.CreateInput) (*model.Task, error) {
	title := strings.TrimSpace(input.Title)
	if title == "" {
		return nil, task.ErrTaskTitleRequired
	}
	if len(title) > 200 {
		return nil, task.ErrTaskTitleTooLong
	}

	taskType := strings.ToLower(strings.TrimSpace(input.Type))
	if taskType == "" {
		taskType = model.TypeChore
	}
	if !model.IsValidType(taskType) {
		return nil, task.ErrInvalidTaskType
	}

	priority := strings.ToLower(strings.TrimSpace(input.Priority))
	if priority == "" {
		priority = model.PriorityMedium
	}
	if !model.IsValidPriority(priority) {
		return nil, task.ErrInvalidPriority
	}

	var assigneeID *string
	if input.AssigneeID != "" {
		aid := input.AssigneeID
		assigneeID = &aid
	}

	parentTaskID, projectOID, err := s.resolveParentAndProject(ctx, input)
	if err != nil {
		return nil, err
	}

	proj, err := s.projectStorage.FindByID(ctx, projectOID)
	if err != nil {
		return nil, fmt.Errorf("find project for task: %w", err)
	}
	if proj.DeletedAt != nil {
		return nil, project.ErrProjectNotFound
	}

	num, err := s.storage.NextNumber(ctx, projectOID)
	if err != nil {
		return nil, fmt.Errorf("generate task number: %w", err)
	}

	tenantID := tenant.MustGet(ctx)
	wf := proj.Settings.StatusWorkflow
	if wf == nil {
		wf = model.DefaultWorkflow()
	}
	if !wf.HasStatus(model.StatusTodo) {
		return nil, task.ErrInvalidStatus
	}

	var depOrder int
	if parentTaskID != nil {
		siblings, sErr := s.storage.FindByParentID(ctx, *parentTaskID)
		if sErr != nil {
			return nil, fmt.Errorf("find siblings: %w", sErr)
		}
		depOrder = len(siblings)
	}

	t := &model.Task{
		SecretTaint:     input.SecretTaint,
		TenantID:        tenantID,
		ProjectID:       projectOID,
		ParentTaskID:    parentTaskID,
		DependencyOrder: depOrder,
		Key:             fmt.Sprintf("%s-%d", proj.Key, num),
		Number:          num,
		Title:           title,
		Description:     strings.TrimSpace(input.Description),
		Status:          model.StatusTodo,
		Type:            taskType,
		Priority:        priority,
		AssigneeID:      assigneeID,
	}
	if err := applyCreateGTDFields(t, input); err != nil {
		return nil, err
	}
	if err := applyCreateLinks(ctx, t, input); err != nil {
		return nil, err
	}

	if err := s.storage.Create(ctx, t); err != nil {
		return nil, fmt.Errorf("create task: %w", err)
	}

	s.publishEvent(ctx, "task.created", tenantID, t)
	s.log.Info("task created", zap.String("key", t.Key), zap.String("tenantID", tenantID))
	return t, nil
}

// GetByID returns a task by its ObjectID hex string.
func (s *TaskService) GetByID(ctx context.Context, id string) (*model.Task, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	return s.storage.FindByID(ctx, oid)
}

// List returns all active tasks for a project.
func (s *TaskService) List(ctx context.Context, projectID string) ([]*model.Task, error) {
	oid, err := bson.ObjectIDFromHex(projectID)
	if err != nil {
		return nil, project.ErrProjectNotFound
	}
	return s.storage.FindByProjectID(ctx, oid)
}

// Update validates and applies changes to an existing task. When a subtask's status
// changes to/from "done", triggers auto-complete or auto-revert of the parent task.
func (s *TaskService) Update(ctx context.Context, id string, input *task.UpdateInput) (*model.Task, error) {
	if input.CloseDirect {
		return s.closeDirect(ctx, id, input)
	}
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}

	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, fmt.Errorf("find task for update: %w", err)
	}

	oldStatus := t.Status
	oldDescription := t.Description

	if err := s.applyUpdateFields(ctx, t, input); err != nil {
		return nil, err
	}
	if err := applyGTDFields(t, input); err != nil {
		return nil, err
	}
	if err := applyRepeat(t, input); err != nil {
		return nil, err
	}

	// BlockedBy validation — only for subtasks.
	// nil = don't change, empty slice = clear, non-empty = set new blockers.
	if input.BlockedBy != nil {
		if len(input.BlockedBy) == 0 {
			t.BlockedBy = nil
		} else {
			blockedByOIDs, bErr := s.parseAndValidateBlockedBy(ctx, t, input.BlockedBy)
			if bErr != nil {
				return nil, bErr
			}
			t.BlockedBy = blockedByOIDs
		}
	}

	if err := s.applyDependsOn(ctx, t, input, oldStatus); err != nil {
		return nil, err
	}
	syncCompletedAt(t, oldStatus)

	tenantID := tenant.MustGet(ctx)

	// Record status change in embedded history + cross-domain audit log.
	if input.Status != nil && t.Status != oldStatus {
		note := ""
		if input.Reason != nil {
			note = *input.Reason
		}
		s.recordStatusChange(ctx, t, oldStatus, tenantID, note, input.Auto)
	}

	if err := s.storage.Update(ctx, t); err != nil {
		return nil, fmt.Errorf("update task: %w", err)
	}
	s.recordDescriptionChange(ctx, t, oldDescription)
	s.spawnNextOccurrence(ctx, t, oldStatus)
	if t.Status == model.StatusDone && oldStatus != model.StatusDone {
		s.publishEvent(ctx, "task.completed", tenant.MustGet(ctx), t)
	}

	// Auto-clear stale flag when a status change occurs on a stale task.
	if input.Status != nil && t.Status != oldStatus && t.IsStale() {
		if clearErr := s.storage.ClearStale(ctx, t.ID); clearErr != nil {
			s.log.Warn("clear stale flag failed", zap.Error(clearErr), zap.String("key", t.Key))
		}
	}

	s.publishEvent(ctx, "task.updated", tenantID, t)
	if input.Status != nil && t.Status != oldStatus {
		notify(ctx, s.watcher, task.Change{TaskID: t.ID, Kind: task.ChangeStatus, From: oldStatus, To: t.Status})
	}
	// A direct close passes through review without handing over: no prod check run.
	if !input.Auto {
		s.startProdChecksOnReview(ctx, t, oldStatus)
	}

	// Auto-complete/revert parent when subtask status changes.
	if t.ParentTaskID != nil && input.Status != nil && t.Status != oldStatus {
		// A cancelled subtask no longer holds the parent open either.
		// A parked (someday) subtask does not hold it open (HERO-147).
		if model.IsClosed(t.Status) || model.IsParked(t.Status) {
			if acErr := s.checkParentAutoComplete(ctx, *t.ParentTaskID); acErr != nil {
				s.log.Warn("auto-complete check failed", zap.Error(acErr))
			}
		} else if model.IsClosed(oldStatus) || model.IsParked(oldStatus) {
			if arErr := s.checkParentAutoRevert(ctx, *t.ParentTaskID); arErr != nil {
				s.log.Warn("auto-revert check failed", zap.Error(arErr))
			}
		}
	}

	s.log.Info("task updated", zap.String("key", t.Key), zap.String("tenantID", tenantID))
	return t, nil
}
