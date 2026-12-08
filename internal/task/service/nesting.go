// Package service — nesting.go holds the helpers for multi-level subtasks
// (action groups): depth checks on create, collecting descendants for a
// cascading delete, and walking auto-revert up the ancestor chain.
//
// Depth is not stored on the task; it is derived by walking ParentTaskID
// up. With at most task.MaxTaskDepth levels that is a few lookups, and
// there is no stored field to backfill or keep in sync.
package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// taskDepth returns the level of t: 1 for a root task, 2 for its child...
// The walk stops at MaxTaskDepth+1 so corrupt data (a parent cycle) cannot
// loop forever; such a task simply counts as too deep.
func (s *TaskService) taskDepth(ctx context.Context, t *model.Task) (int, error) {
	depth := 1
	for cur := t; cur.ParentTaskID != nil && depth <= task.MaxTaskDepth; depth++ {
		parent, err := s.storage.FindByID(ctx, *cur.ParentTaskID)
		if err != nil {
			return 0, fmt.Errorf("find ancestor: %w", err)
		}
		cur = parent
	}
	return depth, nil
}

// descendants returns every task below id, level by level. Lookup errors
// are logged and that branch skipped, so a delete still removes the rest.
func (s *TaskService) descendants(ctx context.Context, id bson.ObjectID) []*model.Task {
	var out []*model.Task
	level := []bson.ObjectID{id}
	for depth := 0; len(level) > 0 && depth < task.MaxTaskDepth; depth++ {
		var next []bson.ObjectID
		for _, pid := range level {
			children, err := s.storage.FindByParentID(ctx, pid)
			if err != nil {
				s.log.Warn("find subtasks for cascade delete", zap.Error(err), zap.String("parentID", pid.Hex()))
				continue
			}
			for _, c := range children {
				out = append(out, c)
				next = append(next, c.ID)
			}
		}
		level = next
	}
	return out
}

// revertGrandparent continues auto-revert one level up, so reopening a
// deep subtask reopens every done ancestor.
func (s *TaskService) revertGrandparent(ctx context.Context, parent *model.Task) error {
	if parent.ParentTaskID == nil {
		return nil
	}
	return s.checkParentAutoRevert(ctx, *parent.ParentTaskID)
}
