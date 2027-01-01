package view

import (
	"context"

	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/logctx"
)

// TierViews resolves the effective tier of many tasks at once; the tier
// service answers it.
type TierViews interface {
	TaskViews(ctx context.Context, tasks []*taskmodel.Task) ([]tasktier.TaskView, error)
}

// WithTierViews shows each subtask's tier as a chip on its row. Without it the
// rows have no tier chip.
func (h *Handler) WithTierViews(t TierViews) *Handler {
	h.tiers = t
	return h
}

// addTiers sets the tier chip of every item with one batched lookup (one read
// per project, not one request per row). A failure is logged and the rows
// show no chip: a missing hint must not break the task page.
func (h *Handler) addTiers(ctx context.Context, subtasks []*taskmodel.Task, items []views.TaskItem) {
	if h.tiers == nil || len(subtasks) == 0 {
		return
	}
	vs, err := h.tiers.TaskViews(tasktier.WithRenderMemo(ctx), subtasks)
	if err != nil || len(vs) != len(items) {
		logctx.L(ctx, h.log).Warn("subtask tiers unavailable", zap.Error(err))
		return
	}
	for i := range vs {
		items[i].Tier = views.TierMarkOf(&vs[i])
	}
}
