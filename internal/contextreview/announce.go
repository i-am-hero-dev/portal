package contextreview

import (
	"context"

	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/event/model"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/logctx"
)

// announce tells the hub that an inbox item was added, so the sidebar's
// inbox count and open pages follow without a reload. The item is already
// stored: a failed publish is logged, not retried (a retry of the activity
// finds the item and adds nothing).
func (r *Reviewer) announce(ctx context.Context, t *thoughtmodel.Thought) {
	if r.Publisher == nil {
		return
	}
	evt, err := eventmodel.NewEvent("thought.created", t.TenantID, "context-review", t)
	if err != nil {
		logctx.L(ctx, r.Log).Warn("create thought.created event", zap.Error(err))
		return
	}
	if err := r.Publisher.Publish(ctx, evt); err != nil {
		logctx.L(ctx, r.Log).Warn("publish thought.created", zap.Error(err))
	}
}
