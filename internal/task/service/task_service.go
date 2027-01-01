// Package service provides task business logic.
package service

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/audit"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/answerby"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

var _ task.Service = (*TaskService)(nil)

// TaskService implements task.Service.
// SetHostedStop registers the hub's task ownership fence.
func (s *TaskService) SetHostedStop(stop func(context.Context, bson.ObjectID) error) {
	s.stopHosted = stop
}

type TaskService struct {
	stopHosted     func(context.Context, bson.ObjectID) error
	hostedGoal     func(context.Context, bson.ObjectID) error // optional: the task's text changed
	wake           func(context.Context, bson.ObjectID)       // optional: when a check task comes back
	storage        task.Storage
	projectStorage project.Storage
	publisher      event.Publisher
	auditSvc       audit.Service
	log            *zap.Logger
	descHistory    task.DescriptionHistoryStorage // optional
	watcher        task.Watcher                   // optional
	triage         task.QuestionTriage            // optional: sorts agents' questions
	libraries      task.Publisher                 // optional: publishes a library on the owner's yes
	tagChecker     task.TagChecker                // optional, set by the hub
	prodChecks     task.ProdCheckStarter          // optional, set by the hub (HERO-145)
	closeGate      task.CloseGate                 // optional, set by the hub: tier person_check
	pulls          task.PullStates                // optional: the pull requests of tasks that are not merged
	epicGate       EpicGate                       // optional: the QA findings that block a close
	closeHold      task.CloseHold                 // optional: reviews that must say ok first
	linkFiles      task.LinkFilesHook             // optional: reads the linked repo files
	handOverGate   task.HandOverGate              // optional, set by the hub: a move to review needs a report
	handBackGate   task.HandBackGate              // optional, set by the hub: no hand-over of a backed head
	reviewHook     task.ReviewHook                // optional, set by the hub: records the actual tier
	createHook     task.CreateHook                // optional: predicts the tier of a new task
	contentHook    task.ContentHook               // optional: predicts again after an early edit
	reviewOn       bool                           // review agent-made tasks against the PRD (off by default)
	notes          questionNotes                  // optional, set by the hub: comment on a parent that waits for answers
	holds          task.Holds                     // optional: what a task waits for
	sentBacks      task.SentBacks                 // optional, set by the hub: see returnUnheld
	holdTimer      task.HoldTimer                 // optional: ends a hold at its date
	holdEnded      holdEnded                      // optional, see SetHoldEnded
	people         task.People                    // optional, set by the hub: who may be an assignee
}

// Create validates input, looks up the project key, generates an atomic task number,
// and creates a new task with a JIRA-like key (e.g., HERO-1).
func (s *TaskService) Create(ctx context.Context, input *task.CreateInput) (*model.Task, error) {
	title := cleanTitle(input.Title)
	if title == "" {
		return nil, task.ErrTaskTitleRequired
	}
	if utf8.RuneCountInString(title) > 200 {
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

	parent, projectOID, err := s.resolveParentAndProject(ctx, input)
	if err != nil {
		return nil, err
	}
	var parentTaskID *bson.ObjectID
	if parent != nil {
		parentTaskID = &parent.ID
	}

	proj, err := s.projectStorage.FindByID(ctx, projectOID)
	if err != nil {
		return nil, fmt.Errorf("find project for task: %w", err)
	}
	if proj.DeletedAt != nil {
		return nil, project.ErrProjectNotFound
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
		SecFinding:      input.SecFinding,
		TenantID:        tenantID,
		ProjectID:       projectOID,
		ParentTaskID:    parentTaskID,
		DependencyOrder: depOrder,
		Title:           title,
		Description:     strings.TrimSpace(input.Description),
		Status:          model.StatusTodo,
		Type:            taskType,
		Priority:        priority,
		AssigneeID:      assigneeID,
		CreatedBy:       creator(ctx, input),
		Finding:         input.Code.Finding,
		FindingRound:    input.Code.FindingRound,
		FiledPoints:     input.Code.FiledPoints,
	}
	if input.Code.Someday {
		t.Status = model.StatusSomeday
	}
	if err = applyCreateGTDFields(t, input); err != nil {
		return nil, err
	}
	if err = s.applyCreateLinks(ctx, t, input); err != nil {
		return nil, err
	}
	// Taken after every check: a refused task must not leave a gap in the keys.
	if t.Number, err = s.storage.NextNumber(ctx, projectOID); err != nil {
		return nil, fmt.Errorf("generate task number: %w", err)
	}
	t.Key = fmt.Sprintf("%s-%d", proj.Key, t.Number)
	s.startReview(ctx, t, proj, input)

	if err := task.StoreNew(ctx, s.storage, t); err != nil {
		return nil, fmt.Errorf("create task: %w", err)
	}
	ctx = answerby.PastRequest(ctx) // stored: what follows does not stop with the request
	if err := s.undoIfProjectGone(ctx, t); err != nil {
		return nil, err
	}

	s.publishEvent(ctx, "task.created", tenantID, t)
	s.mootParentSplit(ctx, parentTaskID)
	s.reopenIfClosedMeanwhile(ctx, parent)
	s.notifyCreated(ctx, t)
	s.notifyLinkFiles(ctx, t.ID, nil, t.Links)
	s.syncWake(ctx, t.ID, nil, t.WakeAt())
	s.announceAssignee(ctx, t, "")
	logctx.L(ctx, s.log).Info("task created", zap.String("key", t.Key), zap.String("tenantID", tenantID))
	return t, nil
}

// GetByID returns a task by its ObjectID hex string.
func (s *TaskService) GetByID(ctx context.Context, id string) (*model.Task, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	if t, ok := task.Loaded(ctx, id); ok {
		return t, nil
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
