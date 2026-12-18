package service

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// cleanTitle trims a task title and turns control characters (CR, LF, NUL,
// tab...) into spaces. A title ends up in email subjects, log lines and
// one-line UI cells; a line break there is a header-injection vector
// (HERO-342). Replacing, not rejecting, keeps pasted multi-line titles working.
func cleanTitle(raw string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, raw))
}

// applyUpdateFields applies the mutable fields from UpdateInput to the task.
func (s *TaskService) applyUpdateFields(ctx context.Context, t *model.Task, input *task.UpdateInput) error {
	if input.Title != nil {
		title := cleanTitle(*input.Title)
		if title == "" {
			return task.ErrTaskTitleRequired
		}
		if len(title) > 200 {
			return task.ErrTaskTitleTooLong
		}
		t.Title = title
	}
	if input.Description != nil {
		t.Description = strings.TrimSpace(*input.Description)
	}
	if input.Status != nil {
		if err := s.validateStatusTransition(ctx, t, *input.Status, input); err != nil {
			return err
		}
	}
	if input.Type != nil {
		typ := strings.ToLower(strings.TrimSpace(*input.Type))
		if !model.IsValidType(typ) {
			return task.ErrInvalidTaskType
		}
		t.Type = typ
	}
	if input.Priority != nil {
		p := strings.ToLower(strings.TrimSpace(*input.Priority))
		if !model.IsValidPriority(p) {
			return task.ErrInvalidPriority
		}
		t.Priority = p
	}
	if input.AssigneeID != nil {
		aid, aErr := s.resolveAssignee(ctx, *input.AssigneeID)
		if aErr != nil {
			return aErr
		}
		if aid == "" {
			t.AssigneeID = nil
		} else {
			t.AssigneeID = &aid
		}
	}
	return applyLinks(ctx, t, input)
}

// validateStatusTransition checks if the status change is allowed by the project workflow.
func (s *TaskService) validateStatusTransition(ctx context.Context, t *model.Task, newStatus string, input *task.UpdateInput) error {
	newStatus = strings.ToLower(strings.TrimSpace(newStatus))
	if newStatus == model.StatusCancelled {
		return applyCancel(t, input.Reason)
	}
	if newStatus == model.StatusSomeday {
		return applySomeday(t, input.Reason)
	}
	proj, err := s.projectStorage.FindByID(ctx, t.ProjectID)
	if err != nil {
		return fmt.Errorf("load project for workflow: %w", err)
	}
	wf := proj.Settings.StatusWorkflow
	if wf == nil {
		wf = model.DefaultWorkflow()
	}
	if !wf.HasStatus(newStatus) {
		return task.ErrInvalidStatus
	}
	// Leaving cancelled (reactivation) or someday (the decision to do it)
	// may go to any workflow status: the workflow has no transitions out of
	// a built-in status it does not know.
	reactivate := t.Status == model.StatusCancelled || t.Status == model.StatusSomeday
	if !input.Checkoff && !reactivate && !wf.IsValidTransition(t.Status, newStatus) {
		return transitionError(wf, t.Status, newStatus)
	}
	if newStatus == model.StatusDone && t.Status != model.StatusDone {
		if err := s.checkCloseGate(ctx, t); err != nil {
			return err
		}
	}
	t.Status, t.CancelReason = newStatus, ""
	return nil
}

// parseAndValidateBlockedBy validates blockedBy IDs: they must exist, be siblings, and not create cycles.
// Cycle detection uses BFS to walk the full transitive dependency graph.
func (s *TaskService) parseAndValidateBlockedBy(
	ctx context.Context, t *model.Task, blockedByHex []string,
) ([]bson.ObjectID, error) {
	if t.ParentTaskID == nil {
		return nil, errx.Validation("only subtasks can have blockedBy dependencies")
	}
	oids := make([]bson.ObjectID, 0, len(blockedByHex))
	for _, hex := range blockedByHex {
		bid, err := bson.ObjectIDFromHex(hex)
		if err != nil {
			return nil, fmt.Errorf("invalid blocked-by ID %s: %w", hex, err)
		}
		if bid == t.ID {
			return nil, task.ErrCircularDependency
		}
		blocker, err := s.storage.FindByID(ctx, bid)
		if err != nil {
			return nil, fmt.Errorf("blocked-by task %s not found: %w", hex, err)
		}
		if !objectIDsEqual(blocker.ParentTaskID, t.ParentTaskID) {
			return nil, errx.Validation("blocked-by task must be a sibling (same parent)")
		}
		oids = append(oids, bid)
	}
	// BFS cycle detection: walk transitive blockedBy from each proposed blocker
	// and check whether any path leads back to the current task.
	if err := s.detectCycle(ctx, t.ID, oids); err != nil {
		return nil, err
	}
	return oids, nil
}

// detectCycle performs BFS from the proposed blockers through transitive blockedBy
// edges to detect if any path leads back to targetID.
func (s *TaskService) detectCycle(ctx context.Context, targetID bson.ObjectID, blockers []bson.ObjectID) error {
	visited := map[bson.ObjectID]bool{}
	queue := make([]bson.ObjectID, len(blockers))
	copy(queue, blockers)

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == targetID {
			return task.ErrCircularDependency
		}
		if visited[cur] {
			continue
		}
		visited[cur] = true

		dep, err := s.storage.FindByID(ctx, cur)
		if err != nil {
			continue // best-effort: missing task can't form a cycle
		}
		for _, next := range dep.BlockedBy {
			if !visited[next] {
				queue = append(queue, next)
			}
		}
	}
	return nil
}

// objectIDsEqual compares two optional ObjectID pointers.
func objectIDsEqual(a, b *bson.ObjectID) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func (s *TaskService) publishEvent(ctx context.Context, eventType, tenantID string, data any) {
	evt, err := eventmodel.NewEvent(eventType, tenantID, "task-service", data)
	if err != nil {
		s.log.Error("create event", zap.Error(err), zap.String("type", eventType))
		return
	}
	if err := s.publisher.Publish(ctx, evt); err != nil {
		s.log.Warn("failed to publish event", zap.Error(err), zap.String("type", eventType))
	}
}

// resolveParentAndProject validates parent task for subtask creation or
// parses the project ID for root-level tasks.
func (s *TaskService) resolveParentAndProject(
	ctx context.Context, input *task.CreateInput,
) (retParent *bson.ObjectID, retProject bson.ObjectID, retErr error) {
	if input.ParentTaskID != "" {
		parentOID, pErr := bson.ObjectIDFromHex(input.ParentTaskID)
		if pErr != nil {
			return nil, bson.ObjectID{}, task.ErrParentNotFound
		}
		parent, pErr := s.storage.FindByID(ctx, parentOID)
		if pErr != nil {
			return nil, bson.ObjectID{}, task.ErrParentNotFound
		}
		depth, dErr := s.taskDepth(ctx, parent)
		if dErr != nil {
			return nil, bson.ObjectID{}, dErr
		}
		if depth >= task.MaxTaskDepth {
			return nil, bson.ObjectID{}, task.ErrSubtaskNesting
		}
		return &parentOID, parent.ProjectID, nil
	}
	projOID, pErr := bson.ObjectIDFromHex(input.ProjectID)
	if pErr != nil {
		return nil, bson.ObjectID{}, project.ErrProjectNotFound
	}
	return nil, projOID, nil
}
