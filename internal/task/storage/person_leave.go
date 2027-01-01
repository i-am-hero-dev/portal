package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
)

// ClaimedFor lists the tasks of the tenant that person, or an agent of theirs,
// holds now. Only the id and the claim are read.
func (s *MongoStorage) ClaimedFor(ctx context.Context, person string, now time.Time) ([]*model.Task, error) {
	return s.ofPerson(ctx, person, claimField, bson.D{
		{Key: "deletedAt", Value: nil},
		{Key: fieldClaimExpires, Value: bson.D{{Key: "$gt", Value: now}}},
		{Key: "$or", Value: bson.A{bson.D{{Key: "claim.ownerID", Value: person}}, bson.D{{Key: fieldClaimActor, Value: person}}}},
	})
}

// AssignedTo lists the tasks of the tenant assigned to person, closed and
// deleted ones too: a restored task must not come back with them. Only the id
// is read.
func (s *MongoStorage) AssignedTo(ctx context.Context, person string) ([]*model.Task, error) {
	return s.ofPerson(ctx, person, "_id", bson.D{{Key: fieldAssignee, Value: person}})
}

// Unassign clears the assignee while it is still person.
func (s *MongoStorage) Unassign(ctx context.Context, id bson.ObjectID, person string) (bool, error) {
	f, err := scopedChecked(ctx, bson.D{{Key: "_id", Value: id}, {Key: fieldAssignee, Value: person}})
	if err != nil {
		return false, err
	}
	res, err := s.coll.UpdateOne(ctx, f, bson.D{
		{Key: opUnset, Value: bson.D{{Key: fieldAssignee, Value: ""}}},
		{Key: "$set", Value: bson.D{{Key: "updatedAt", Value: s.timeFn()}}},
		nextRev(),
	})
	if err != nil {
		return false, fmt.Errorf("clear assignee: %w", err)
	}
	return res.ModifiedCount == 1, nil
}

const fieldAssignee = "assigneeID"

func (s *MongoStorage) ofPerson(ctx context.Context, person, field string, filter bson.D) ([]*model.Task, error) {
	if person == "" {
		return nil, fmt.Errorf("tasks of a person: no person given")
	}
	f, err := scopedChecked(ctx, filter)
	if err != nil {
		return nil, err
	}
	cur, err := s.coll.Find(ctx, f, options.Find().SetProjection(bson.D{{Key: field, Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find tasks of a person: %w", err)
	}
	var out []*model.Task
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode tasks of a person: %w", err)
	}
	return out, nil
}
