package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

const (
	fieldClaimWaitsAt  = "claim.waits.at"
	fieldWaitReleases  = "waitReleases"
	fieldWaitReleaseID = "waitReleases.id"

	opGt = "$gt"
	// dbNow is the time of the database inside an update.
	dbNow = "$$NOW"
)

// ParkedClaims returns the urgent tasks in progress of all tenants whose claim is active
// and has waited since before or longer. Only what ReleaseWait compares is read.
func (s *MongoStorage) ParkedClaims(ctx context.Context, since, now time.Time) ([]*model.Task, error) {
	return s.findAnywhere(ctx, bson.D{
		{Key: fieldClaimWaitsAt, Value: bson.D{{Key: opLte, Value: since}}},
		{Key: fieldClaimExpires, Value: bson.D{{Key: opGt, Value: now}}},
		{Key: "status", Value: model.StatusInProgress},
		{Key: "priority", Value: bson.D{{Key: "$in", Value: bson.A{model.PriorityCritical, model.PriorityHigh}}}},
		{Key: "deletedAt", Value: nil},
	}, "tenantID", "key", "projectID", "status", "priority", claimField)
}

// UndoneWaitReleases returns the tasks of all tenants with a release that is not dealt with.
func (s *MongoStorage) UndoneWaitReleases(ctx context.Context) ([]*model.Task, error) {
	return s.findAnywhere(ctx, bson.D{{Key: fieldWaitReleaseID, Value: bson.D{{Key: opExists, Value: true}}}, {Key: "deletedAt", Value: nil}},
		"tenantID", "key", claimField, fieldWaitReleases)
}

// findAnywhere reads some fields of tasks of every tenant, for the jobs of the waiter.
func (s *MongoStorage) findAnywhere(ctx context.Context, filter bson.D, fields ...string) ([]*model.Task, error) {
	cur, err := s.coll.Find(ctx, filter, options.Find().SetProjection(project(fields, 1)))
	if err != nil {
		return nil, fmt.Errorf("find tasks of all tenants: %w", err)
	}
	var out []*model.Task
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode tasks of all tenants: %w", err)
	}
	return out, nil
}

// ReleaseWait ends the waiting claim of seen, moves the task to todo and keeps r on it, in
// one update. It holds only while the task has the status, the priority and the very claim
// and wait of seen, and the claim did not run out; else task.ErrTaskChanged. A renewal
// by the hook changes none of these. Every time it stores is the database's.
func (s *MongoStorage) ReleaseWait(ctx context.Context, seen *model.Task, r *model.WaitRelease, ch *model.StatusChange, ev *model.ClaimEvent) error {
	c := seen.Claim
	filter, err := scopedChecked(ctx, bson.D{
		{Key: "_id", Value: seen.ID}, {Key: "deletedAt", Value: nil}, {Key: "status", Value: seen.Status}, {Key: "priority", Value: seen.Priority},
		{Key: fieldClaimActor, Value: c.ActorID}, {Key: fieldClaimedAt, Value: c.ClaimedAt},
		{Key: fieldClaimWaitsAt, Value: c.Waits.At}, {Key: "claim.waits.for", Value: c.Waits.For},
		{Key: "$expr", Value: bson.D{{Key: opGt, Value: bson.A{"$" + fieldClaimExpires, dbNow}}}},
	})
	if err != nil {
		return err
	}
	res, err := s.coll.UpdateOne(ctx, filter, append(endClaim(), bson.D{{Key: "$set", Value: bson.D{
		{Key: "status", Value: bson.D{{Key: opLiteral, Value: ch.To}}},
		{Key: "statusHistory", Value: appended("statusHistory", ch, "changedAt")},
		{Key: "lastStatusChangeAt", Value: dbNow},
		{Key: "updatedAt", Value: dbNow},
		{Key: "claimLog", Value: bson.D{{Key: opSlice, Value: bson.A{appended("claimLog", ev, "at"), -model.MaxClaimLog}}}},
		{Key: fieldWaitReleases, Value: appended(fieldWaitReleases, r, "at")},
		{Key: model.FieldRev, Value: bson.D{{Key: "$add", Value: bson.A{bson.D{{Key: "$ifNull", Value: bson.A{"$" + model.FieldRev, 0}}}, 1}}}},
	}}}, bson.D{{Key: opUnset, Value: bson.A{"staleAt", "daysSinceLastChange"}}})) // it moved
	if err != nil {
		return fmt.Errorf("release a waiting claim: %w", err)
	}
	if res.MatchedCount == 0 {
		return task.ErrTaskChanged
	}
	return nil
}

// appended is the list field with entry at its end, whose field at is the time of the
// database. The entry is a literal: text of an agent can start with a "$".
func appended(field string, entry any, at string) bson.D {
	last := bson.D{{Key: "$mergeObjects", Value: bson.A{bson.D{{Key: opLiteral, Value: entry}}, bson.D{{Key: at, Value: dbNow}}}}}
	return bson.D{{Key: "$concatArrays", Value: bson.A{emptyIfMissing("$" + field), bson.A{last}}}}
}

// WaitReleaseDone takes the release off the task: everything that follows it is done.
func (s *MongoStorage) WaitReleaseDone(ctx context.Context, taskID, releaseID bson.ObjectID) error {
	_, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{{Key: "_id", Value: taskID}}),
		bson.D{{Key: "$pull", Value: bson.D{{Key: fieldWaitReleases, Value: bson.D{{Key: "id", Value: releaseID}}}}}})
	if err != nil {
		return fmt.Errorf("end the release of a waiting claim: %w", err)
	}
	return nil
}
