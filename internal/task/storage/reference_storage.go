// Package storage — reference_storage.go implements MongoDB operations for
// the embedded references array on task documents.
// Uses atomic $push/$pull to add/remove references without loading the full document.
package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// AddReference atomically appends a reference to the task's references array.
// Uses $push to add without loading the full document. Also bumps updatedAt.
func (s *MongoStorage) AddReference(ctx context.Context, taskID bson.ObjectID, ref *model.Reference) error {
	filter := scoped(ctx, bson.D{
		{Key: "_id", Value: taskID},
		{Key: "deletedAt", Value: nil},
	})
	update := bson.D{
		{Key: opPush, Value: bson.D{{Key: "references", Value: ref}}},
		{Key: "$set", Value: bson.D{{Key: "updatedAt", Value: s.timeFn()}}},
	}
	result, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("add reference: %w", err)
	}
	if result.MatchedCount == 0 {
		return task.ErrTaskNotFound
	}
	return nil
}

// RemoveReference atomically removes a reference by URL from the task's references array.
// Uses $pull first to check ModifiedCount, then bumps updatedAt separately.
// Combining $pull + $set in one update makes ModifiedCount always 1 (from $set),
// masking the case where $pull found nothing to remove.
func (s *MongoStorage) RemoveReference(ctx context.Context, taskID bson.ObjectID, url string) error {
	filter := scoped(ctx, bson.D{
		{Key: "_id", Value: taskID},
		{Key: "deletedAt", Value: nil},
	})
	pullUpdate := bson.D{
		{Key: "$pull", Value: bson.D{{Key: "references", Value: bson.D{{Key: "url", Value: url}}}}},
	}
	result, err := s.coll.UpdateOne(ctx, filter, pullUpdate)
	if err != nil {
		return fmt.Errorf("remove reference: %w", err)
	}
	if result.MatchedCount == 0 {
		return task.ErrTaskNotFound
	}
	if result.ModifiedCount == 0 {
		return errx.NotFound("reference not found on this task")
	}
	// Bump updatedAt after successful removal.
	setUpdate := bson.D{{Key: "$set", Value: bson.D{{Key: "updatedAt", Value: s.timeFn()}}}}
	if _, err := s.coll.UpdateOne(ctx, filter, setUpdate); err != nil {
		return fmt.Errorf("bump updatedAt after reference removal: %w", err)
	}
	return nil
}
