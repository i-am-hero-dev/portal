package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// The fields of model.Repair.
const (
	repairGrant   = "repair.grant"
	repairStarted = "repair.started"
	repairHandoff = "repair.handoff"
	repairRuns    = "repair.runs"
	repairOver    = "repair.over"
)

// notStartedRepair matches a task that a session may claim: no repair run's agent works
// on it. Every write of a claim carries it and removes the grant, so a claim and
// StartRepair exclude each other.
func notStartedRepair() bson.E { return bson.E{Key: repairStarted, Value: nil} }

// withoutGrant takes the right to start from a repair run when the save of t puts the
// task on hold or out of review: for good, also when it comes back at once.
func withoutGrant(update bson.D, t *model.Task) bson.D {
	if t.HeldBy == nil && t.Status == model.StatusReview {
		return update
	}
	return append(update, bson.E{Key: opUnset, Value: bson.D{{Key: repairGrant, Value: ""}}})
}

// freeForRepair matches a task that a repair run may work on: in review, not held, no
// live claim.
func freeForRepair(taskID bson.ObjectID, now time.Time) bson.D {
	return bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil},
		{Key: "status", Value: model.StatusReview}, {Key: "heldBy", Value: nil},
		{Key: "$or", Value: bson.A{bson.D{{Key: claimField, Value: nil}}, bson.D{{Key: "claim.expiresAt", Value: bson.D{{Key: "$lte", Value: now}}}}}},
	}
}

// nilOr matches a field that is empty or has the value.
func nilOr(field string, v any) bson.E {
	return bson.E{Key: field, Value: bson.D{{Key: "$in", Value: bson.A{nil, v}}}}
}

func (s *MongoStorage) repairWrite(ctx context.Context, what string, filter, update bson.D) (bool, error) {
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, filter), update)
	if err != nil {
		return false, fmt.Errorf("%s the repair: %w", what, err)
	}
	return res.MatchedCount == 1, nil
}

// GrantRepair gives run runID the right to start its agent on the task, once in the life
// of the run. False: the task is not free, another run has it, or this run had its grant;
// the task tells which.
func (s *MongoStorage) GrantRepair(ctx context.Context, taskID, runID bson.ObjectID, now time.Time) (bool, error) {
	filter := append(freeForRepair(taskID, now),
		bson.E{Key: repairGrant, Value: nil}, notStartedRepair(), bson.E{Key: repairHandoff, Value: nil},
		bson.E{Key: repairRuns, Value: bson.D{{Key: "$ne", Value: runID}}})
	return s.repairWrite(ctx, "grant", filter, bson.D{
		nextRev(), // a save that was checked before the grant is checked again, so it keeps the grant
		{Key: "$set", Value: bson.D{{Key: repairGrant, Value: runID}}},
		{Key: "$addToSet", Value: bson.D{{Key: repairRuns, Value: runID}}},
	})
}

// StartRepair turns the grant of run runID into its start. Asking again after a lost
// answer finds its own start, also when the task was put on hold since: the start came
// first. False: the run must not start.
func (s *MongoStorage) StartRepair(ctx context.Context, taskID, runID bson.ObjectID, now time.Time) (bool, error) {
	filter := append(freeForRepair(taskID, now), bson.E{Key: repairGrant, Value: runID})
	ok, err := s.repairWrite(ctx, "start", filter, bson.D{
		{Key: "$set", Value: bson.D{{Key: repairStarted, Value: runID}}},
		{Key: opUnset, Value: bson.D{{Key: repairGrant, Value: ""}}},
	})
	if ok || err != nil {
		return ok, err
	}
	t, err := s.FindByID(ctx, taskID)
	if err != nil {
		return false, err
	}
	return t.Repair != nil && t.Repair.Started != nil && *t.Repair.Started == runID, nil
}

// HandOffRepair ends the run of h on the task (its grant, its start, any grant to come)
// and marks the task as being handed over by the try of h. False: another run has the
// task, the hand-over was decided, a later try has it, or the task is gone; the task
// tells which.
func (s *MongoStorage) HandOffRepair(ctx context.Context, taskID bson.ObjectID, h model.RepairHandoff) (bool, error) {
	filter := bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil},
		nilOr(repairGrant, h.RunID), nilOr(repairStarted, h.RunID),
		{Key: repairOver, Value: bson.D{{Key: "$ne", Value: h.RunID}}},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: repairHandoff, Value: nil}},
			bson.D{{Key: repairHandoff + ".runID", Value: h.RunID}, {Key: repairHandoff + ".try", Value: bson.D{{Key: "$lt", Value: h.Try}}}},
		}},
	}
	return s.repairWrite(ctx, "hand over", filter, bson.D{
		{Key: "$set", Value: bson.D{{Key: repairHandoff, Value: h}}},
		{Key: opUnset, Value: bson.D{{Key: repairGrant, Value: ""}, {Key: repairStarted, Value: ""}}},
		{Key: "$addToSet", Value: bson.D{{Key: repairRuns, Value: h.RunID}}},
	})
}

// DecideRepair ends the hand-over for good: no try of this run takes the task again.
// False: a later try has it.
func (s *MongoStorage) DecideRepair(ctx context.Context, taskID bson.ObjectID, h model.RepairHandoff) (bool, error) {
	filter := bson.D{{Key: "_id", Value: taskID}, {Key: repairHandoff + ".runID", Value: h.RunID}, {Key: repairHandoff + ".try", Value: h.Try}}
	return s.repairWrite(ctx, "decide", filter, bson.D{
		{Key: opUnset, Value: bson.D{{Key: repairHandoff, Value: ""}}},
		{Key: "$addToSet", Value: bson.D{{Key: repairOver, Value: h.RunID}}},
	})
}
