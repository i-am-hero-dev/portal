package apps

import (
	"context"
	"time"

	"go.uber.org/zap"

	deliverysvc "iamhero.dev/internal/delivery/service"
)

// untiePulls takes the pull requests of other tasks out of the delivery records, next
// to the start. Call it after wireAutoMerge, which sets who looks at a freed task.
func untiePulls(deliveries *deliverysvc.Service, log *zap.Logger) {
	if deliveries == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := deliveries.UntieStray(ctx); err != nil {
			log.Warn("pull requests of other tasks not all untied, the next start goes on", zap.Error(err))
		}
	}()
}
