// Package service — move_service.go changes a task's parent and leaves a
// line in the task's history. TaskService.Update does the move and its
// guards (parent.go); this wrapper adds what Update cannot: a system
// comment "Parent: A → B", because TaskService has no comment service. The
// MCP tool and the task page both go through it, so the history reads the
// same wherever the move came from.
package service

import (
	"context"
	"errors"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// MoveService moves tasks between parents.
type MoveService struct {
	tasks    task.Service
	comments task.CommentService
	log      *zap.Logger
}

// NewMoveService creates the service; all arguments are required.
func NewMoveService(tasks task.Service, comments task.CommentService, log *zap.Logger) (*MoveService, error) {
	if tasks == nil || comments == nil || log == nil {
		return nil, errors.New("move service: tasks, comments and log are required")
	}
	return &MoveService{tasks: tasks, comments: comments, log: log}, nil
}

// SetParent puts the task under newParentID ("" detaches it to the top
// level) and returns the stored task. The task's own subtasks move with it.
// A move to the parent it already has changes nothing and writes no history.
func (m *MoveService) SetParent(ctx context.Context, taskID, newParentID string) (*model.Task, error) {
	return m.Update(ctx, taskID, &task.UpdateInput{ParentTaskID: &newParentID})
}

// Update is TaskService.Update plus the history line when input moves the
// task (input.ParentTaskID set). The move and the other fields go through
// one Update call, which checks everything before it stores anything: a
// refused field (an unknown dependency, a bad status) leaves the parent, the
// history and both parents' states as they were.
func (m *MoveService) Update(ctx context.Context, taskID string, input *task.UpdateInput) (*model.Task, error) {
	before, err := m.tasks.GetByID(ctx, taskID)
	if err != nil {
		return nil, err
	}
	oldLabel, err := m.parentLabel(ctx, before)
	if err != nil {
		return nil, err
	}
	after, err := m.tasks.Update(ctx, taskID, input)
	if err != nil {
		return nil, err
	}
	newLabel, err := m.parentLabel(ctx, after)
	if err != nil {
		return nil, err
	}
	if oldLabel == newLabel {
		return after, nil
	}
	note := fmt.Sprintf("Parent: %s → %s", oldLabel, newLabel)
	if _, err := m.comments.CreateTyped(ctx, taskID, note, model.CommentSystem); err != nil {
		// The move is done; a missing history line must not fail the call.
		logctx.L(ctx, m.log).Warn("parent change comment failed", zap.Error(err), zap.String("key", after.Key))
	}
	return after, nil
}

// parentLabel is the key of the task's parent, or "none" at the top level.
func (m *MoveService) parentLabel(ctx context.Context, t *model.Task) (string, error) {
	if t.ParentTaskID == nil {
		return "none", nil
	}
	p, err := m.tasks.GetByID(ctx, t.ParentTaskID.Hex())
	if err != nil {
		return "", fmt.Errorf("find parent of %s: %w", t.Key, err)
	}
	return p.Key, nil
}
