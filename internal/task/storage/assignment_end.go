package storage

import (
	"context"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/task/model"
)

const (
	lastEndField     = "lastAssignmentEnd"
	fieldLastEndID   = "lastAssignmentEnd.id"
	fieldLastEndAt   = "lastAssignmentEnd.endedAt"
	fieldRecalled    = "recalled"
	opCond           = "$cond"
	exprAssignment   = "$" + assignmentField
	exprExpiresAt    = "$" + fieldAssignmentExpires
	exprLastEnd      = "$" + lastEndField
	exprAssignmentID = "$" + fieldAssignmentID
)

// keepEnd is the value of lastAssignmentEnd in a pipeline that removes or replaces the
// assignment: built from the stored one in the same write, else what was there.
func keepEnd(how any, at any, more ...bson.E) bson.D {
	end := bson.D{}
	for _, f := range []string{"id", "sessionID", "sessionName", "messageID", "settle", "assignedAt", "seenAt", fieldRecalled} {
		end = append(end, bson.E{Key: f, Value: exprAssignment + "." + f})
	}
	end = append(append(end, bson.E{Key: "how", Value: how}, bson.E{Key: "endedAt", Value: at}), more...)
	return bson.D{{Key: opCond, Value: bson.A{bson.D{{Key: "$ifNull", Value: bson.A{exprAssignmentID, false}}}, end, exprLastEnd}}}
}

// keepEndUnlessExpired is keepEnd for an end that one past its time does not take: it
// ran out before, and stays expired.
func keepEndUnlessExpired(how string, now time.Time) bson.D {
	ran := bson.D{{Key: opLte, Value: bson.A{exprExpiresAt, now}}}
	return keepEnd(
		bson.D{{Key: opCond, Value: bson.A{ran, model.EndExpired, how}}},
		bson.D{{Key: opCond, Value: bson.A{ran, exprExpiresAt, now}}})
}

// MarkRecalled implements task.HandoffStorage. The assignment is marked first: one that
// becomes the end before the second write takes the mark along.
func (s *MongoStorage) MarkRecalled(ctx context.Context, taskID, id bson.ObjectID) error {
	for _, at := range []string{assignmentField, lastEndField} {
		_, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{{Key: "_id", Value: taskID}, {Key: at + ".id", Value: id}}),
			bson.D{{Key: "$set", Value: bson.D{{Key: at + "." + fieldRecalled, Value: true}}}})
		if err != nil {
			return fmt.Errorf("mark assignment as recalled: %w", err)
		}
	}
	return nil
}

// FindEnded returns the open tasks with an assignment that ended or ran out after since.
func (s *MongoStorage) FindEnded(ctx context.Context, projectID *bson.ObjectID, since, now time.Time, limit int) ([]*model.Task, error) {
	open := bson.D{isOpen()}
	out, err := s.findSorted(ctx, open, fieldLastEndAt, bson.D{{Key: "$gt", Value: since}}, projectID, limit, newestFirst)
	if err != nil {
		return nil, err
	}
	ran := bson.D{{Key: "$gt", Value: since}, {Key: opLte, Value: now}}
	more, err := s.findSorted(ctx, open, fieldAssignmentExpires, ran, projectID, limit, newestFirst)
	if err != nil {
		return nil, err
	}
	out = mergeByID(out, more, len(out)+len(more))
	slices.SortStableFunc(out, func(a, b *model.Task) int { return b.NewestEnd(now).EndedAt.Compare(a.NewestEnd(now).EndedAt) })
	return out[:min(len(out), limit)], nil
}

// ClearAssignment implements task.HandoffStorage. A session that acknowledged the
// assignment since a was read keeps it.
func (s *MongoStorage) ClearAssignment(ctx context.Context, taskID bson.ObjectID, a *model.Assignment, how string, at time.Time) (bool, error) {
	filter := unseen(taskID, a)
	if how == model.EndWithdrawn {
		filter = append(filter, stillActive())
	}
	return s.updateMatched(ctx, "clear assignment", filter, mongo.Pipeline{
		{{Key: "$set", Value: bson.D{{Key: lastEndField, Value: keepEndUnlessExpired(how, at)}}}},
		{{Key: opUnset, Value: assignmentField}},
	})
}

// stillActive matches while the assignment has not run out by the database's clock at the write.
func stillActive() bson.E {
	return bson.E{Key: "$expr", Value: bson.D{{Key: "$gt", Value: bson.A{exprExpiresAt, "$$NOW"}}}}
}

// DropAssignment implements task.HandoffStorage: its message was never sent, so no end. One
// that ran out meanwhile stays: it is an end already.
func (s *MongoStorage) DropAssignment(ctx context.Context, taskID bson.ObjectID, a *model.Assignment) (bool, error) {
	return s.updateMatched(ctx, "drop assignment", append(unseen(taskID, a), stillActive()), bson.D{{Key: opUnset, Value: bson.D{{Key: assignmentField, Value: ""}}}})
}

// unseen matches a while its SeenAt is still the one in a.
func unseen(taskID bson.ObjectID, a *model.Assignment) bson.D {
	var seen any // null matches an assignment without the field
	if a.SeenAt != nil {
		seen = *a.SeenAt
	}
	return bson.D{{Key: "_id", Value: taskID}, {Key: fieldAssignmentID, Value: a.ID}, {Key: fieldAssignmentSeen, Value: seen}}
}

// RefuseAssignment implements task.HandoffStorage.
func (s *MongoStorage) RefuseAssignment(ctx context.Context, taskID, id bson.ObjectID, comment *bson.ObjectID, at time.Time) (bool, error) {
	var more []bson.E
	if comment != nil {
		more = append(more, bson.E{Key: "comment", Value: *comment})
	}
	return s.updateMatched(ctx, "refuse assignment",
		bson.D{{Key: "_id", Value: taskID}, {Key: fieldAssignmentID, Value: id}},
		mongo.Pipeline{
			{{Key: "$set", Value: append(refusing(at), bson.E{Key: lastEndField, Value: keepEnd(model.EndRefused, at, more...)})}},
			{{Key: opUnset, Value: assignmentField}},
		})
}
