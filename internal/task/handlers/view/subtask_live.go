package view

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/utc"
)

// WithLiveness shows on subtask rows which agent session works on them now
// (HERO-248). Without it rows show the claim only.
func (h *Handler) WithLiveness(r agentevent.LivenessReader) *Handler {
	h.liveness = r
	return h
}

// subtaskItems converts subtasks for the list and adds their liveness with
// one batched query. A read failure is logged and the rows show the claim
// only: a missing hint must not break the task page.
func (h *Handler) subtaskItems(ctx context.Context, subtasks []*taskmodel.Task) []views.TaskItem {
	items := views.FromModels(subtasks)
	if h.liveness == nil || len(subtasks) == 0 {
		return items
	}
	ids := make([]bson.ObjectID, len(subtasks))
	for i, t := range subtasks {
		ids[i] = t.ID
	}
	m, err := h.liveness.LivenessFor(ctx, ids)
	if err != nil {
		h.log.Warn("subtask liveness unavailable", zap.Error(err))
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
