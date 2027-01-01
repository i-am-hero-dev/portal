package view

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	spendmodel "iamhero.dev/internal/spend/model"
)

// WithDeliveries lets the report card show the task's delivery (merged PR,
// deployed to prod) as machine evidence (HERO-254).
func WithDeliveries(r DeliveryReader) CommentOption {
	return func(h *CommentHandler) { h.deliveries = r }
}

// ReviewPrices reads the price of each hosted review of a task, by the session of
// its reviewer.
type ReviewPrices interface {
	ReviewPrices(ctx context.Context, taskID bson.ObjectID) (map[string]spendmodel.ReviewPrice, error)
}

// WithReviewPrices shows on each review what its hosted session cost.
func WithReviewPrices(r ReviewPrices) CommentOption {
	return func(h *CommentHandler) { h.prices = r }
}

// WithTabBadges puts the badges of the other tabs into the comments tab, so the
// page needs no second request for them.
func WithTabBadges(b TabBadges) CommentOption {
	return func(h *CommentHandler) { h.badges = b }
}
