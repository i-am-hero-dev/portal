package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
)

var _ interface {
	FindHeld(context.Context, bson.ObjectID) ([]*model.Task, error)
	FindWaitingFor(context.Context, bson.ObjectID) ([]bson.ObjectID, error)
	FindMayBeHeldAnywhere(context.Context) ([]*model.Task, error)
	FindAllHeld(context.Context) ([]bson.ObjectID, error)
	FindMayCloseAnywhere(context.Context) ([]*model.Task, error)
} = (*MongoStorage)(nil)

const (
	heldTaskField = "heldBy.taskID"
	heldFromField = "heldFrom"
)

// inWorkStatus matches the tasks in one of the workflow statuses, also those on
// hold that go back to one of them.
func inWorkStatus(statuses bson.A) bson.E {
	return bson.E{Key: "$or", Value: bson.A{
		bson.D{{Key: "status", Value: bson.D{{Key: "$in", Value: statuses}}}},
		bson.D{{Key: heldFromField, Value: bson.D{{Key: "$in", Value: statuses}}}},
	}}
}

// FindHeld returns the tasks of the project that are on hold, oldest first.
// Only the fields the project page shows are read.
func (s *MongoStorage) FindHeld(ctx context.Context, projectID bson.ObjectID) ([]*model.Task, error) {
	return s.findForHold(ctx, scoped(ctx, bson.D{
		{Key: "projectID", Value: projectID},
		{Key: "deletedAt", Value: nil},
		{Key: "status", Value: model.StatusHold},
	}), "key", titleField, "status", heldFromField)
}

// FindWaitingFor returns the ids of the open tasks that depend on the task or
// were put on hold for it.
func (s *MongoStorage) FindWaitingFor(ctx context.Context, id bson.ObjectID) ([]bson.ObjectID, error) {
	list, err := s.findForHold(ctx, scoped(ctx, bson.D{
		{Key: "deletedAt", Value: nil},
		{Key: "status", Value: bson.D{{Key: opNotIn, Value: append(model.ClosedStatuses(), model.StatusSomeday)}}},
		{Key: "$or", Value: bson.A{bson.D{{Key: "dependsOn", Value: id}}, bson.D{{Key: heldTaskField, Value: id}}}},
	}), "_id")
	return idsOf(list), err
}

// FindAllHeld returns the ids of the tasks of the tenant that are on hold.
func (s *MongoStorage) FindAllHeld(ctx context.Context) ([]bson.ObjectID, error) {
	list, err := s.findForHold(ctx, scoped(ctx, bson.D{{Key: "deletedAt", Value: nil}, {Key: "status", Value: model.StatusHold}}), "_id")
	return idsOf(list), err
}

func idsOf(list []*model.Task) []bson.ObjectID {
	ids := make([]bson.ObjectID, 0, len(list))
	for _, t := range list {
		ids = append(ids, t.ID)
	}
	return ids
}

// FindMayBeHeldAnywhere returns the open tasks of all tenants that are on hold,
// depend on a task, asked a question, were put on hold by hand, are in review, or are in
// progress after one: the back can say that it waits.
func (s *MongoStorage) FindMayBeHeldAnywhere(ctx context.Context) ([]*model.Task, error) {
	some := bson.D{{Key: opExists, Value: true}}
	return s.findForHold(ctx, bson.D{
		{Key: "deletedAt", Value: nil},
		{Key: "status", Value: bson.D{{Key: opNotIn, Value: append(model.ClosedStatuses(), model.StatusSomeday)}}},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: "status", Value: bson.D{{Key: "$in", Value: bson.A{model.StatusReview, model.StatusHold}}}}},
			bson.D{{Key: "status", Value: model.StatusInProgress}, {Key: "statusHistory.to", Value: model.StatusReview}},
			bson.D{{Key: "dependsOn.0", Value: some}},
			bson.D{{Key: "questions.0", Value: some}},
			bson.D{{Key: "heldBy.kind", Value: some}},
		}},
	}, "tenantID")
}

// FindMayCloseAnywhere returns the tasks of all tenants in review or on hold, what a
// merge may close, with what their questions ask to merge.
func (s *MongoStorage) FindMayCloseAnywhere(ctx context.Context) ([]*model.Task, error) {
	return s.findForHold(ctx, bson.D{
		{Key: "deletedAt", Value: nil},
		{Key: "status", Value: bson.D{{Key: "$in", Value: bson.A{model.StatusReview, model.StatusHold}}}},
	}, "tenantID", "questions.id", "questions.mergePR", "questions.answeredAt", "questions.triage")
}

func (s *MongoStorage) findForHold(ctx context.Context, filter bson.D, fields ...string) ([]*model.Task, error) {
	cur, err := s.coll.Find(ctx, filter, options.Find().SetProjection(project(fields, 1)).
		SetSort(bson.D{{Key: numberField, Value: 1}}).SetBatchSize(waitBatch))
	if err != nil {
		return nil, fmt.Errorf("find tasks for a hold: %w", err)
	}
	var out []*model.Task
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode tasks for a hold: %w", err)
	}
	return out, nil
}

// waitingIndexes are behind FindWaitingFor, which runs after every change of a task.
func waitingIndexes() []mongo.IndexModel {
	by := func(field string) mongo.IndexModel {
		return mongo.IndexModel{Keys: bson.D{{Key: field, Value: 1}}, Options: options.Index().SetSparse(true)}
	}
	return []mongo.IndexModel{by("dependsOn"), by(heldTaskField)}
}
