// Package service — parent.go moves a task under another parent, to the top
// level, or between epics. An epic can grow past what one list holds, and
// splitting it used to mean cancelling and recreating tasks, which loses
// their keys, scenarios, dependencies and history.
//
// The guards live here, next to the data: no self-parent, no cycle (a task
// cannot go under its own descendant), the same project only, and the
// whole moved branch must still fit task.MaxTaskDepth. Counters such as
// "2/5" are computed from the children on every read, so they follow the
// move on their own; what needs work is the auto-complete/auto-revert of the
// two parents (see finishParentMove).
package service

import (
	"context"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// parentMove remembers what applyParent changed, so finishParentMove can
// settle the two parents after the task itself is stored.
type parentMove struct {
	oldParent *bson.ObjectID
	newParent *bson.ObjectID
}

// applyParent applies input.ParentTaskID to t in memory (nothing is stored
// yet): nil = unchanged, "" = detach to the top level, otherwise the hex ID
// of the new parent. It returns nil when the parent does not change.
func (s *TaskService) applyParent(ctx context.Context, t *model.Task, input *task.UpdateInput) (*parentMove, error) {
	if input.ParentTaskID == nil {
		return nil, nil
	}
	var newParent *model.Task
	if *input.ParentTaskID != "" {
		p, err := s.validateNewParent(ctx, t, *input.ParentTaskID)
		if err != nil {
			return nil, err
		}
		newParent = p
	}
	var newID *bson.ObjectID
	if newParent != nil {
		newID = &newParent.ID
	}
	if objectIDsEqual(t.ParentTaskID, newID) {
		return nil, nil
	}
	move := &parentMove{oldParent: t.ParentTaskID, newParent: newID}
	t.ParentTaskID = newID
	// Last in the new sibling order; a top-level task has no order.
	t.DependencyOrder = 0
	if newID != nil {
		siblings, err := s.storage.FindByParentID(ctx, *newID)
		if err != nil {
			return nil, fmt.Errorf("find new siblings: %w", err)
		}
		t.DependencyOrder = len(siblings)
	}
	// blockedBy only means something between siblings of one parent.
	t.BlockedBy = nil
	return move, nil
}

// validateNewParent loads the wanted parent and refuses the moves that
// would corrupt the tree.
func (s *TaskService) validateNewParent(ctx context.Context, t *model.Task, parentHex string) (*model.Task, error) {
	oid, err := bson.ObjectIDFromHex(parentHex)
	if err != nil {
		return nil, task.ErrParentNotFound
	}
	if oid == t.ID {
		return nil, errx.Validation("a task cannot be its own parent")
	}
	parent, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, task.ErrParentNotFound
	}
	if parent.ProjectID != t.ProjectID {
		return nil, errx.Validation("a task can only move under a parent of its own project")
	}
	// Walk up from the new parent: meeting t on the way means the parent is
	// one of t's descendants. The bound keeps corrupt data from looping.
	for cur, i := parent, 0; cur.ParentTaskID != nil && i <= task.MaxTaskDepth; i++ {
		if *cur.ParentTaskID == t.ID {
			return nil, errx.Validation("a task cannot move under its own subtask")
		}
		if cur, err = s.storage.FindByID(ctx, *cur.ParentTaskID); err != nil {
			return nil, fmt.Errorf("find ancestor: %w", err)
		}
	}
	parentDepth, err := s.taskDepth(ctx, parent)
	if err != nil {
		return nil, err
	}
	height, err := s.branchHeight(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	if parentDepth+height > task.MaxTaskDepth {
		return nil, task.ErrSubtaskNesting
	}
	return parent, nil
}

// branchHeight is how many levels the branch rooted at id spans: 1 for a
// task without subtasks, 2 when it has children, and so on.
func (s *TaskService) branchHeight(ctx context.Context, id bson.ObjectID) (int, error) {
	height := 1
	level := []bson.ObjectID{id}
	for len(level) > 0 && height <= task.MaxTaskDepth {
		var next []bson.ObjectID
		for _, pid := range level {
			children, err := s.storage.FindByParentID(ctx, pid)
			if err != nil {
				return 0, fmt.Errorf("find subtasks: %w", err)
			}
			for _, c := range children {
				next = append(next, c.ID)
			}
		}
		if len(next) == 0 {
			break
		}
		height++
		level = next
	}
	return height, nil
}

// finishParentMove runs after the moved task is stored. Best-effort, like
// the other follow-ups of Update: the move itself already happened, so a
// failure is logged.
//   - Siblings that waited on the moved task lose that blocker: it is no
//     longer their sibling.
//   - The old parent may now have only finished subtasks: auto-complete it.
//   - An open task under a finished parent reopens that parent, the same as
//     reopening one of its subtasks would.
func (s *TaskService) finishParentMove(ctx context.Context, t *model.Task, m *parentMove) {
	if m == nil {
		return
	}
	if m.oldParent != nil {
		s.dropBlocker(ctx, *m.oldParent, t.ID)
		if !model.IsClosed(t.Status) && !model.IsParked(t.Status) {
			if err := s.checkParentAutoComplete(ctx, *m.oldParent); err != nil {
				logctx.L(ctx, s.log).Warn("auto-complete old parent after move", zap.Error(err), zap.String("key", t.Key))
			}
		}
		s.tellOldParent(ctx, *m.oldParent)
	}
	if m.newParent != nil && !model.IsClosed(t.Status) && !model.IsParked(t.Status) {
		if err := s.reopenParent(ctx, *m.newParent); err != nil {
			logctx.L(ctx, s.log).Warn("auto-revert new parent after move", zap.Error(err), zap.String("key", t.Key))
		}
	}
}

// tellOldParent says that the parent lost a subtask: the event of the moved task names only
// the new one.
func (s *TaskService) tellOldParent(ctx context.Context, id bson.ObjectID) {
	parent, err := s.storage.FindByID(ctx, id)
	if err != nil {
		logctx.L(ctx, s.log).Warn("load old parent after move", zap.Error(err), zap.String("parentID", id.Hex()))
		return
	}
	s.publishEvent(ctx, "task.updated", tenant.MustGet(ctx), parent, "subtasks")
}

// dropBlocker removes blocker from the blockedBy lists of parent's subtasks.
func (s *TaskService) dropBlocker(ctx context.Context, parent, blocker bson.ObjectID) {
	siblings, err := s.storage.FindByParentID(ctx, parent)
	if err != nil {
		logctx.L(ctx, s.log).Warn("find old siblings after move", zap.Error(err))
		return
	}
	for _, sib := range siblings {
		if !slices.Contains(sib.BlockedBy, blocker) {
			continue
		}
		if _, _, err := task.EditStored(ctx, s.storage, sib.ID, func(sib *model.Task) (bool, error) {
			before := len(sib.BlockedBy)
			sib.BlockedBy = slices.DeleteFunc(sib.BlockedBy, func(b bson.ObjectID) bool { return b == blocker })
			return len(sib.BlockedBy) != before, nil
		}); err != nil {
			logctx.L(ctx, s.log).Warn("drop moved blocker", zap.Error(err), zap.String("key", sib.Key))
		}
	}
}
