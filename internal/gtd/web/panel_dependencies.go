package web

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// DependencyTasks reads only the tasks visible to this request, in ID order.
type DependencyTasks interface {
	ByIDs(context.Context, []bson.ObjectID) ([]*taskmodel.Task, error)
}

// WithDependencyTasks enables one scoped read for all schedule dependencies.
func WithDependencyTasks(tasks DependencyTasks) HandlerOption {
	return func(h *Handler) { h.dependencyTasks = tasks }
}

func (h *Handler) readDependencies(ctx context.Context, ids []bson.ObjectID) []DepView {
	if len(ids) == 0 {
		return nil
	}
	if h.dependencyTasks == nil {
		// Standalone handlers can still use the task service.
		var out []DepView
		for _, id := range ids {
			if t, err := h.tasks.GetByID(ctx, id.Hex()); err == nil {
				out = append(out, depView(t))
			}
		}
		return out
	}
	items, err := h.dependencyTasks.ByIDs(ctx, ids)
	if err != nil {
		logctx.L(ctx, h.log).Warn("schedule dependencies unavailable", zap.Error(err))
		return nil
	}
	out := make([]DepView, 0, len(items))
	for _, t := range items {
		out = append(out, depView(t))
	}
	return out
}

func depView(t *taskmodel.Task) DepView {
	return DepView{ID: t.ID.Hex(), Key: t.Key, Title: t.Title, Done: t.Status == taskmodel.StatusDone}
}
