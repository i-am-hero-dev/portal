package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// SoftDeleteByProject soft-deletes every task of a project, subtasks too. A
// project without tasks is no error. The area limit of the request leaves none
// behind: an area is the project's, so its tasks are all inside or all outside.
func (s *MongoStorage) SoftDeleteByProject(ctx context.Context, projectID bson.ObjectID) error {
	now := s.timeFn()
	_, err := s.coll.UpdateMany(ctx,
		scoped(ctx, bson.D{{Key: "projectID", Value: projectID}, {Key: "deletedAt", Value: nil}}),
		bson.D{{Key: "$set", Value: bson.D{{Key: "deletedAt", Value: now}, {Key: "updatedAt", Value: now}}}})
	if err != nil {
		return fmt.Errorf("soft delete tasks of project: %w", err)
	}
	return nil
}
