package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// fieldSecFinding is the security finding a task is about (model.Task.SecFinding).
const fieldSecFinding = "secFinding"

// FindBySecFinding returns the task of a security finding, also a deleted one: a
// finding whose task a person threw away gets no second one. ErrTaskNotFound: none.
func (s *MongoStorage) FindBySecFinding(ctx context.Context, projectID, findingID bson.ObjectID) (*model.Task, error) {
	filter, err := scopedChecked(ctx, bson.D{{Key: "projectID", Value: projectID}, {Key: fieldSecFinding, Value: findingID}})
	if err != nil {
		return nil, err
	}
	var t model.Task
	err = s.coll.FindOne(ctx, filter).Decode(&t)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, task.ErrTaskNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find the task of a security finding: %w", err)
	}
	return &t, nil
}
