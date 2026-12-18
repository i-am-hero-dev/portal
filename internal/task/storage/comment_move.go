// Package storage — comment_move.go moves comments between tasks (merge).
package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/mg"
)

// MoveToTask re-points every live comment of from at to in one update.
// mergedFrom is set to fromKey only where it is empty, so a comment that
// travels through two merges still names the task it was written on.
// The update is a pipeline because "$ifNull" needs the current value.
func (s *CommentMongoStorage) MoveToTask(ctx context.Context, from, to bson.ObjectID, fromKey string) (int64, error) {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "taskID", Value: from},
		{Key: "deletedAt", Value: nil},
	})
	update := bson.A{bson.D{{Key: "$set", Value: bson.D{
		{Key: "taskID", Value: to},
		{Key: "mergedFrom", Value: bson.D{{Key: "$ifNull", Value: bson.A{"$mergedFrom", fromKey}}}},
		{Key: "updatedAt", Value: s.timeFn()},
	}}}}
	res, err := s.coll.UpdateMany(ctx, filter, update)
	if err != nil {
		return 0, fmt.Errorf("move comments: %w", err)
	}
	return res.ModifiedCount, nil
}
