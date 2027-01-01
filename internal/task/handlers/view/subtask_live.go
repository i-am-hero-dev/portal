package view

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// WithLiveness shows on subtask rows which agent session works on them now.
// Without it rows show the claim only.
func (h *Handler) WithLiveness(r agentevent.LivenessReader) *Handler {
	h.liveness = r
	return h
}

// subtaskRows reads the subtasks of a parent for the list, without the texts
// that a row does not show.
func (h *Handler) subtaskRows(ctx context.Context, parentID string) ([]*taskmodel.Task, error) {
	if light, ok := h.svc.(task.SubtaskRows); ok {
		return light.SubtaskRows(ctx, parentID)
	}
	return h.svc.ListSubtasks(ctx, parentID)
}

// subtaskItems converts subtasks for the list and adds their liveness with
// one batched query. A read failure is logged and the rows show the claim
// only: a missing hint must not break the task page.
func (h *Handler) subtaskItems(ctx context.Context, subtasks []*taskmodel.Task) []views.TaskItem {
	items := views.FromModels(subtasks, readerOf(ctx, h.names, h.log, views.HolderPeople(subtasks, utc.Now())))
	h.addTiers(ctx, subtasks, items)
	addHolds(ctx, h.holds, h.log, subtasks, items)
	if h.liveness == nil || len(subtasks) == 0 {
		return items
	}
	ids := make([]bson.ObjectID, len(subtasks))
	for i, t := range subtasks {
		ids[i] = t.ID
	}
	m, err := h.liveness.LivenessFor(ctx, ids)
	if err != nil {
		logctx.L(ctx, h.log).Warn("subtask liveness unavailable", zap.Error(err))
		return items
	}
	now := utc.Now()
	for i, t := range subtasks {
		if l, ok := m[t.ID]; ok {
			lv := views.BuildLiveness(l, now)
			items[i].Live = &lv
		}
	}
	return items
}
