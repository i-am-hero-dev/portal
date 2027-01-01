package web

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	taskviews "iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/logctx"
)

// WithHolds shows on rows what a task waits for.
func WithHolds(t task.Holds) HandlerOption {
	return func(h *Handler) { h.holds = t }
}

// addHolds sets TaskRow.Waits and TaskRow.Hold with one batched read for the
// whole page. Like the delivery badges it is decoration: a failure is logged
// and the rows do not say what the tasks wait for.
func (h *Handler) addHolds(ctx context.Context, rows []TaskRow) {
	if h.holds == nil {
		return
	}
	var tasks []*taskmodel.Task
	at := map[bson.ObjectID]int{}
	for i := range rows {
		if id, err := bson.ObjectIDFromHex(rows[i].ID); err == nil {
			at[id] = i
			t := &taskmodel.Task{ID: id, Status: rows[i].Status}
			if rows[i].OnHold {
				t.PutOnHold()
			}
			tasks = append(tasks, t)
		}
	}
	held, err := h.holds.Holds(ctx, tasks)
	if err != nil {
		logctx.L(ctx, h.log).Warn("what tasks wait for is unavailable", zap.Error(err))
		return
	}
	for id, w := range held {
		r := &rows[at[id]]
		if r.OnHold {
			r.held = w.Reasons
		}
		if r.Waits = w.Review; w.Review != nil {
			// Named in the text already: no second mark for the same task.
			r.Blockers = slices.DeleteFunc(r.Blockers, func(key string) bool { return slices.Contains(w.Review.Tasks, key) })
		}
		// And the other way round: a blocker has its own mark.
		r.Hold = slices.DeleteFunc(taskviews.HoldBeside(w.Review, r.held), func(x taskmodel.HeldReason) bool {
			return x.Kind == taskmodel.HeldTask && slices.Contains(r.Blockers, x.Ref)
		})
	}
}
