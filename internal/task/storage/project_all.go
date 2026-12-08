package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
)

// FindAllByProjectID returns a project's tasks including subtasks, newest
// first. FindByProjectID leaves subtasks out (the project page nests them);
// a filtered list (MCP list_tasks by status or tag) must see them too.
func (s *MongoStorage) FindAllByProjectID(ctx context.Context, projectID bson.ObjectID) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{
		{Key: "projectID", Value: projectID},
		{Key: "deletedAt", Value: nil},
	})
	cursor, err := s.coll.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "number", Value: -1}}))
	if err != nil {
		return nil, fmt.Errorf("find all tasks by project: %w", err)
	}
	var tasks []*model.Task
	if err := cursor.All(ctx, &tasks); err != nil {
		return nil, fmt.Errorf("decode tasks: %w", err)
	}
	return tasks, nil
}
