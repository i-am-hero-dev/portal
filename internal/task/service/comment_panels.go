package service

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/tenant"
)

// PanelComments reuses the task loaded by the page handler. Comments inherit
// that task's tenant and project scope, without a second task lookup.
func (s *CommentServiceImpl) PanelComments(ctx context.Context, t *model.Task, panel task.CommentPanel) ([]*model.Comment, error) {
	if tid := tenant.Get(ctx); tid == "" || t.TenantID != tid {
		return nil, task.ErrTaskNotFound
	}
	if scope := areascope.From(ctx); scope != nil && !slices.Contains(scope.ProjectIDs, t.ProjectID) {
		return nil, task.ErrTaskNotFound
	}
	type panelStorage interface {
		FindPanelComments(context.Context, bson.ObjectID, task.CommentPanel) ([]*model.Comment, error)
	}
	if storage, ok := s.storage.(panelStorage); ok {
		return storage.FindPanelComments(ctx, t.ID, panel)
	}
	return s.storage.FindByTaskID(ctx, t.ID)
}
