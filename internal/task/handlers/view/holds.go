package view

import (
	"context"

	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/logctx"
)

// WithHolds shows on the task page what a task waits for.
func (h *Handler) WithHolds(w task.Holds) *Handler {
	h.holds = w
	return h
}

// WithHolds does the same for the live head of the task page.
func (h *DeliveryHandler) WithHolds(w task.Holds) *DeliveryHandler {
	h.holds = w
	return h
}

// addHolds sets TaskItem.Waits and TaskItem.Hold of items, which are tasks in
// the same order, with one batched read. A failure is logged and the items show
// the plain status: a missing hint must not break the task page.
func addHolds(ctx context.Context, w task.Holds, log *zap.Logger, tasks []*taskmodel.Task, items []views.TaskItem) {
	if w == nil {
		return
	}
	m, err := w.Holds(ctx, tasks)
	if err != nil {
		logctx.L(ctx, log).Warn("what tasks wait for is unavailable", zap.Error(err))
		return
	}
	for i, t := range tasks {
		if h := m[t.ID]; h != nil {
			items[i].Waits = h.Review
			if items[i].OnHold {
				items[i].Hold = h.Reasons
			}
		}
	}
}

// addHold is addHolds for one task.
func addHold(ctx context.Context, w task.Holds, log *zap.Logger, t *taskmodel.Task, item *views.TaskItem) {
	one := []views.TaskItem{*item}
	addHolds(ctx, w, log, []*taskmodel.Task{t}, one)
	item.Waits, item.Hold = one[0].Waits, one[0].Hold
}
