package reaction

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// snapshot are the records of one task as one read found them.
type snapshot []Record

// ByTask implements ByTask.
func (s snapshot) ByTask(context.Context, bson.ObjectID) ([]Record, error) { return s, nil }

// Snapshot reads the records of a task for a WithSaved that comes after the read of its
// comments. In that order a hosted verdict that is published between the two reads is
// unpublished in the records or a comment already. Nil records stay nil.
func Snapshot(ctx context.Context, records ByTask, taskID bson.ObjectID) (ByTask, error) {
	if records == nil {
		return nil, nil
	}
	all, err := records.ByTask(ctx, taskID)
	if err != nil {
		return nil, fmt.Errorf("load the saved verdicts: %w", err)
	}
	return snapshot(all), nil
}
