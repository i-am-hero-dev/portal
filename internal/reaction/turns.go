package reaction

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Turns lets one writer at a time count and store a verdict of a task, so that the next
// one counts it. Every path takes it: review_task, a check run and a hosted run.
type Turns interface {
	Do(ctx context.Context, key string, work func(context.Context) error) error
}

// InTurn runs work in the turn of the task; turns nil: a test, or a server without Redis.
func InTurn(ctx context.Context, turns Turns, taskID bson.ObjectID, work func(context.Context) error) error {
	if turns == nil {
		return work(ctx)
	}
	return turns.Do(ctx, taskID.Hex(), work)
}
