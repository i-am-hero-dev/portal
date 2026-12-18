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
	closeGate      task.CloseGate                 // optional, set by the hub: tier person_check
	reviewHook     task.ReviewHook                // optional, set by the hub: records the actual tier
	createHook     task.CreateHook                // optional: predicts the tier of a new task
	answerHook     task.AnswerHook                // optional: acts on an accepted tier split proposal
	reviewOn       bool                           // review agent-made tasks against the PRD (off by default)
	notes          questionNotes                  // optional, set by the hub: comment on a parent that waits for answers
	people         task.People                    // optional, set by the hub: who may be an assignee
}

// Create validates input, looks up the project key, generates an atomic task number,
// and creates a new task with a JIRA-like key (e.g., HERO-1).
func (s *TaskService) Create(ctx context.Context, input *task.CreateInput) (*model.Task, error) {
	title := cleanTitle(input.Title)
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
		aid, aErr := s.resolveAssignee(ctx, input.AssigneeID)
		if aErr != nil {
			return nil, aErr
		}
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
	s.startReview(ctx, t, proj, input)

	if err := s.storage.Create(ctx, t); err != nil {
		return nil, fmt.Errorf("create task: %w", err)
	}

	s.publishEvent(ctx, "task.created", tenantID, t)
	s.mootParentSplit(ctx, parentTaskID)
	s.notifyCreated(ctx, t)
	s.announceAssignee(ctx, t, "")
	s.log.Info("task created", zap.String("key", t.Key), zap.String("tenantID", tenantID))
	return t, nil
}

// GetByID returns a task by its ObjectID hex string.
func (s *TaskService) GetByID(ctx context.Context, id string) (*model.Task, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	t, err := s.storage.FindByID(ctx, oid)
	if err == nil {
		s.healMootQuestions(ctx, t)
	}
	return t, err
}

// List returns all active tasks for a project.
func (s *TaskService) List(ctx context.Context, projectID string) ([]*model.Task, error) {
	oid, err := bson.ObjectIDFromHex(projectID)
	if err != nil {
		return nil, project.ErrProjectNotFound
	}
	return s.storage.FindByProjectID(ctx, oid)
}
