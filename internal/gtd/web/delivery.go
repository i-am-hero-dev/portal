// Package web — delivery.go puts the delivery stage badge (HERO-101) on list rows.
package web

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskviews "iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/logctx"
)

// Deliveries is the part of the delivery service list pages need. An
// interface so this package does not depend on the concrete service.
type Deliveries interface {
	// ByTasks returns the records of the tasks keyed by task ID, in one query.
	ByTasks(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]*deliverymodel.Delivery, error)
}

// WithDeliveries enables the delivery badges. Without it rows have none.
func WithDeliveries(d Deliveries) HandlerOption {
	return func(h *Handler) { h.deliveries = d }
}

// addDelivery sets TaskRow.Delivery for every row whose task has a delivery
// record, with ONE query for the whole page. Like the liveness marks it is
// decoration: a failure is logged and the list renders without badges.
func (h *Handler) addDelivery(ctx context.Context, rows []TaskRow) {
	if h.deliveries == nil || len(rows) == 0 {
		return
	}
	ids := make([]bson.ObjectID, 0, len(rows))
	for i := range rows {
		if oid, err := bson.ObjectIDFromHex(rows[i].ID); err == nil {
			ids = append(ids, oid)
		}
	}
	recs, err := h.deliveries.ByTasks(ctx, ids)
	if err != nil {
		logctx.L(ctx, h.log).Warn("delivery records for list rows", zap.Error(err))
		return
	}
	for i := range rows {
		oid, err := bson.ObjectIDFromHex(rows[i].ID)
		if err != nil {
			continue
		}
		if rec, ok := recs[oid]; ok {
			rows[i].Delivery = taskviews.NewDeliveryView(rec, rows[i].Status)
		}
	}
}
