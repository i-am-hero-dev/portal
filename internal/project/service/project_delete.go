package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// AddDeleteHook registers a cleanup that runs after a project is deleted, for
// data kept in another domain's collections.
func (s *ProjectService) AddDeleteHook(h project.DeleteHook) { s.onDelete = append(s.onDelete, h) }

// Delete soft-deletes a project and its tasks, then runs the delete hooks. The
// tasks go first: when a step fails the project is still there, and deleting it
// again finishes the work. The other way round its tasks would stay on the lists
// with no project to delete. They go once more after the project: a task created
// in between is found then, and one created later is undone by its own creation.
func (s *ProjectService) Delete(ctx context.Context, id string) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return project.ErrProjectNotFound
	}

	p, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	if p.DeletedAt != nil {
		s.clearLateTasks(ctx, oid) // what a delete that broke off left behind
		return project.ErrProjectNotFound
	}
	if s.taskStorage != nil {
		if err := s.taskStorage.SoftDeleteByProject(ctx, oid); err != nil {
			return fmt.Errorf("delete project: %w", err)
		}
	}
	if err := s.storage.SoftDelete(ctx, oid); err != nil {
		return fmt.Errorf("delete project: %w", err)
	}

	// A failed cleanup is logged, not returned: the project is gone either way
	// and deleting it again would not be possible.
	s.clearLateTasks(ctx, oid)
	for _, h := range s.onDelete {
		if err := h.OnProjectDeleted(ctx, oid); err != nil {
			logctx.L(ctx, s.log).Error("project delete cleanup", zap.String("project", id), zap.Error(err))
		}
	}

	tenantID := tenant.MustGet(ctx)
	s.publishEvent(ctx, "project.deleted", tenantID, map[string]string{"id": id})
	return nil
}

// clearLateTasks deletes the tasks that were stored in a project while it was
// being deleted. A failure is logged; deleting the project again repeats it.
func (s *ProjectService) clearLateTasks(ctx context.Context, id bson.ObjectID) {
	if s.taskStorage == nil {
		return
	}
	if err := s.taskStorage.SoftDeleteByProject(context.WithoutCancel(ctx), id); err != nil {
		logctx.L(ctx, s.log).Error("project delete: tasks created meanwhile", zap.String("project", id.Hex()), zap.Error(err))
	}
}
