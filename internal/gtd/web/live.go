// Package web — live.go adds the agent liveness mark to list rows and the
// peek panel from the hook events (internal/agentevent).
package web

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	taskviews "iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// HandlerOption configures optional collaborators of Handler.
type HandlerOption func(*Handler)

// WithLiveness enables the liveness marks. Without it rows have none.
func WithLiveness(r agentevent.LivenessReader) HandlerOption {
	return func(h *Handler) { h.live = r }
}

// addLiveness sets TaskRow.Live for every row that has a bound agent
// session, with ONE query for the whole page. Like the subtask counters it
// is decoration: a failure is logged and the list renders without marks.
func (h *Handler) addLiveness(ctx context.Context, rows []TaskRow) {
	if h.live == nil || len(rows) == 0 {
		return
	}
	ids := make([]bson.ObjectID, 0, len(rows))
	for i := range rows {
		if oid, err := bson.ObjectIDFromHex(rows[i].ID); err == nil {
			ids = append(ids, oid)
		}
	}
	m, err := h.live.LivenessFor(ctx, ids)
	if err != nil {
		logctx.L(ctx, h.log).Warn("agent liveness for list rows", zap.Error(err))
		return
	}
	now := utc.Now()
	for i := range rows {
		oid, err := bson.ObjectIDFromHex(rows[i].ID)
		if err != nil {
			continue
		}
		if l, ok := m[oid]; ok {
			v := taskviews.BuildLiveness(l, now)
			rows[i].Live = &v
		}
	}
}
