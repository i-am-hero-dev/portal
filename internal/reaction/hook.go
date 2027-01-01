package reaction

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// Hook has every hand-over planned after next, the read of its tier, was started.
type Hook struct {
	Next  task.ReviewHook
	Start *Starter
}

var (
	_ task.ReviewHook = Hook{}
	_ task.HandOvers  = Hook{}
)

// HandedOver implements task.HandOvers.
func (h Hook) HandedOver(ctx context.Context, taskID bson.ObjectID) error {
	return h.Start.HandedOver(ctx, taskID)
}

// BeforeReview implements task.ReviewHook.
func (h Hook) BeforeReview(ctx context.Context, t *taskmodel.Task) error {
	return h.Next.BeforeReview(ctx, t)
}

// OnReview implements task.ReviewHook.
func (h Hook) OnReview(ctx context.Context, t *taskmodel.Task) error {
	return errors.Join(h.Next.OnReview(ctx, t), h.Start.HandedOver(ctx, t.ID))
}
