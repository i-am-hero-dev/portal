package main

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	evmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// deliveryChanged has the open pages of a task show its delivery record again. A page that
// missed it catches up on its next refresh.
func deliveryChanged(pub event.Publisher, log *zap.Logger) func(ctx context.Context, taskID bson.ObjectID) {
	return func(ctx context.Context, taskID bson.ObjectID) {
		if pub == nil {
			return
		}
		evt, err := evmodel.NewEvent(live.DeliveryChangedTopic, tenant.Get(ctx), "automerge", map[string]string{"taskID": taskID.Hex()})
		if err == nil {
			err = pub.Publish(ctx, evt)
		}
		if err != nil {
			logctx.L(ctx, log).Warn("open task pages not told of the merge gate", zap.String("task", taskID.Hex()), zap.Error(err))
		}
	}
}
