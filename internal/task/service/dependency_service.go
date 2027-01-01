// Package service — dependency_service.go implements cross-task dependencies.
//
// DependsOn links a task to other tasks (any project of the same tenant) that
// must be done first. Unlike BlockedBy, which orders sibling subtasks, this is
// the general "can't finish X before Y" relation, used by
// the "available / next actions" view and by agents picking work.
package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// maxDependencies keeps the dependency list small enough to check on every
// status change without a query per request becoming expensive.
const maxDependencies = 50

// maxCycleWalk bounds the cycle-detection graph walk.
const maxCycleWalk = 500

// parseDependsOn validates proposed dependencies: valid IDs of existing
// tasks visible to this tenant, not the task itself, no duplicates, and no
// cycle through other tasks' DependsOn. A dependency the task has already is
// kept when it is not found: it was deleted, or the caller may not see it, and
// neither is a reason to refuse a change of the others.
func (s *TaskService) parseDependsOn(ctx context.Context, t *model.Task, hexIDs []string) ([]bson.ObjectID, error) {
	if len(hexIDs) > maxDependencies {
		return nil, errx.Validation(fmt.Sprintf("a task can depend on at most %d tasks", maxDependencies))
	}
	seen := make(map[bson.ObjectID]bool, len(hexIDs))
	oids := make([]bson.ObjectID, 0, len(hexIDs))
	for _, hex := range hexIDs {
		oid, err := bson.ObjectIDFromHex(strings.TrimSpace(hex))
		if err != nil {
			return nil, errx.Validation("invalid dependency ID: " + hex)
		}
		if oid == t.ID {
			return nil, task.ErrCircularDependency
		}
		if seen[oid] {
			continue
		}
		seen[oid] = true
		// Tenant-scoped lookup: a task of another tenant reads as not found.
		_, err = s.storage.FindByID(ctx, oid)
		if err != nil && (!errors.Is(err, task.ErrTaskNotFound) || !slices.Contains(t.DependsOn, oid)) {
			return nil, errx.Validation("dependency task not found: " + hex)
		}
		oids = append(oids, oid)
	}
	if err := s.detectDependencyCycle(ctx, t.ID, oids); err != nil {
		return nil, err
	}
	return oids, nil
}

// detectDependencyCycle walks DependsOn edges from the proposed dependencies
// and fails if any path leads back to targetID.
func (s *TaskService) detectDependencyCycle(ctx context.Context, targetID bson.ObjectID, deps []bson.ObjectID) error {
	visited := map[bson.ObjectID]bool{}
	queue := append([]bson.ObjectID(nil), deps...)
	for len(queue) > 0 && len(visited) < maxCycleWalk {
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
			continue // a missing task cannot close a cycle
		}
		queue = append(queue, dep.DependsOn...)
	}
	return nil
}

// OpenDependencies returns the dependencies of t that are not done yet.
// Deleted or unreadable dependencies are treated as resolved, so removing a
// task never leaves another one blocked forever.
func (s *TaskService) OpenDependencies(ctx context.Context, t *model.Task) ([]*model.Task, error) {
	open := make([]*model.Task, 0, len(t.DependsOn))
	for _, id := range t.DependsOn {
		dep, err := s.storage.FindByID(ctx, id)
		if err != nil {
			continue
		}
		if !model.IsClosed(dep.Status) { // a cancelled dependency no longer blocks
			open = append(open, dep)
		}
	}
	return open, nil
}

// checkDependenciesDone blocks moving t to done while dependencies are open.
func (s *TaskService) checkDependenciesDone(ctx context.Context, t *model.Task) error {
	open, err := s.OpenDependencies(ctx, t)
	if err != nil {
		return err
	}
	if len(open) == 0 {
		return nil
	}
	keys := make([]string, 0, len(open))
	for _, d := range open {
		keys = append(keys, d.Key)
	}
	return errx.Validation("task depends on unfinished tasks: " + strings.Join(keys, ", "))
}

// applyDependsOn applies input.DependsOn (nil = unchanged, empty = clear) and
// then refuses a move to done while any dependency is still open. Checked
// after the new dependencies are set, so an update can't sneak both through.
func (s *TaskService) applyDependsOn(ctx context.Context, t *model.Task, input *task.UpdateInput, oldStatus string) error {
	if input.DependsOn != nil {
		if len(input.DependsOn) == 0 {
			t.DependsOn = nil
		} else {
			deps, err := s.parseDependsOn(ctx, t, input.DependsOn)
			if err != nil {
				return err
			}
			t.DependsOn = deps
		}
	}
	if input.Status != nil && t.Status == model.StatusDone && oldStatus != model.StatusDone {
		if err := s.checkDependenciesDone(ctx, t); err != nil {
			return err
		}
		if err := s.checkQuestionsAnswered(t); err != nil {
			return err
		}
		return s.checkSubtasksClosed(ctx, t, input)
	}
	if input.Status != nil && t.Status == model.StatusReview && oldStatus != model.StatusReview && !input.HandOverUnreported && !input.RestoresReview {
		if ids := t.UnreportedScenarios(); len(ids) > 0 {
			return &task.UnreportedScenariosError{IDs: ids}
		}
	}
	return nil
}
