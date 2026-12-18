package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	"iamhero.dev/pkg/tenant"
)

// AddDeleteHook registers a cleanup that runs after a project is deleted, for
// data kept in another domain's collections.
func (s *ProjectService) AddDeleteHook(h project.DeleteHook) { s.onDelete = append(s.onDelete, h) }

// Delete soft-deletes a project, then runs the delete hooks.
func (s *ProjectService) Delete(ctx context.Context, id string) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return project.ErrProjectNotFound
	}

	if err := s.storage.SoftDelete(ctx, oid); err != nil {
		return fmt.Errorf("delete project: %w", err)
	}

	// A failed cleanup is logged, not returned: the project is gone either way
	// and the left-over rows are only unreachable data.
	for _, h := range s.onDelete {
		if err := h.OnProjectDeleted(ctx, oid); err != nil {
			s.log.Error("project delete cleanup", zap.String("project", id), zap.Error(err))
		}
	}

	tenantID := tenant.MustGet(ctx)
	s.publishEvent(ctx, "project.deleted", tenantID, map[string]string{"id": id})
	return nil
}
