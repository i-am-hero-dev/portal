// Package storage — claim_storage.go sets and clears agent claims atomically.
package storage

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

const (
	claimField       = "claim"
	fieldClaimedAt   = "claim.claimedAt"
	fieldClaimStarts = "claimStarts"
)

// SetClaim writes the claim only if nobody else holds an active one; the
// condition is part of the update filter, so two agents racing for the same
// task cannot both win. A claim ends a waiting assignment in the same write:
// the task is taken, by whomever. A new claim is added to claimStarts there too.
// An agent gets no task whose text a session settles. A renewal needs the claim that it renews: one released meanwhile stays ended.
func (s *MongoStorage) SetClaim(ctx context.Context, taskID bson.ObjectID, claim *model.Claim, now time.Time) (bool, error) {
	fields := bson.D{
		{Key: "_id", Value: taskID},
		{Key: "deletedAt", Value: nil},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: claimField, Value: nil}},
			bson.D{{Key: "claim.expiresAt", Value: bson.D{{Key: "$lte", Value: now}}}},
			bson.D{heldBy(claim.ActorID)},
		}},
		notStartedRepair(),
	}
	if claim.ActorType != string(actor.TypeUser) { // a claim would end the step and let the text go unread
		settled := bson.D{{Key: "$or", Value: bson.A{
			bson.D{{Key: fieldAssignmentSettle, Value: nil}}, bson.D{{Key: fieldAssignmentExpires, Value: bson.D{{Key: opLte, Value: now}}}},
		}}}
		fields = append(fields, bson.E{Key: "$and", Value: bson.A{settled}})
	}
	// A claim ends a waiting assignment and says so.
	set := bson.D{
		{Key: claimField, Value: bson.D{{Key: "$literal", Value: claim}}},
		{Key: lastEndField, Value: keepEndUnlessExpired(model.EndClaimed, now)},
	}
	if len(claim.Beats) <= 1 { // a renewal carries the beats before it
		start := model.ClaimStart{ByID: claim.ActorID, ByType: claim.ActorType, ByName: claim.ActorName, At: claim.ClaimedAt}
		set = append(set, bson.E{Key: fieldClaimStarts, Value: bson.D{{Key: "$concatArrays", Value: bson.A{
			emptyIfMissing("$" + fieldClaimStarts), bson.A{bson.D{{Key: "$literal", Value: start}}},
		}}}})
	} else {
		fields = append(fields, bson.E{Key: fieldClaimedAt, Value: claim.ClaimedAt})
	}
	update := mongo.Pipeline{
		{{Key: "$set", Value: set}},
		{{Key: opUnset, Value: bson.A{assignmentField, repairGrant}}},
	}
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, fields), update)
	if err != nil {
		return false, fmt.Errorf("set claim: %w", err)
	}
	if res.MatchedCount == 1 {
		return true, nil
	}
	if _, err := s.FindByID(ctx, taskID); err != nil {
		return false, err
	}
	return false, nil
}

// ownerMatch makes an empty owner match nothing: claims written before
// ownerID existed have no field, and "" must not equal "missing".
func ownerMatch(ownerID string) any {
	if ownerID == "" {
		return bson.D{{Key: "$in", Value: bson.A{}}}
	}
	return ownerID
}

// ClearClaim removes the claim held by actorID or by the same person
// (ownerID), or any claim when force.
func (s *MongoStorage) ClearClaim(ctx context.Context, taskID bson.ObjectID, actorID, ownerID string, force bool) error {
	f := bson.D{{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}}
	if !force {
		f = append(f, bson.E{Key: "$or", Value: bson.A{
			bson.D{heldBy(actorID)},
			bson.D{{Key: "claim.ownerID", Value: ownerMatch(ownerID)}},
		}})
	}
	return s.unsetClaim(ctx, taskID, f)
}

// ClearClaimExact removes the claim only while it is still the very claim the
// caller looked at: same holder and same ClaimedAt. A claim taken by someone
// else in between (or an expired one taken over) does not match, so a release
// decided on stale data cannot clear a newer holder's lease.
func (s *MongoStorage) ClearClaimExact(ctx context.Context, taskID bson.ObjectID, actorID string, claimedAt time.Time) error {
	f := bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil},
		{Key: fieldClaimActor, Value: actorID}, {Key: fieldClaimedAt, Value: claimedAt},
	}
	return s.unsetClaim(ctx, taskID, f)
}

// RenewClaim moves an active claim's expiry forward to until. The filter
// holds the whole rule: the claim must still be active at now and end before
// until, so a renewal never shortens a lease and never revives an expired
// or released claim (no claim is created). Returns whether it wrote.
func (s *MongoStorage) RenewClaim(ctx context.Context, taskID bson.ObjectID, now, until time.Time) (bool, error) {
	filter := scoped(ctx, bson.D{
		{Key: "_id", Value: taskID},
		{Key: "deletedAt", Value: nil},
		{Key: "claim.expiresAt", Value: bson.D{{Key: "$gt", Value: now}, {Key: "$lt", Value: until}}},
		notStartedRepair(),
	})
	update := bson.D{
		{Key: "$set", Value: bson.D{{Key: "claim.expiresAt", Value: until}}},
		{Key: opUnset, Value: bson.D{{Key: repairGrant, Value: ""}}}, // decided before the claim ran out, stored after
		{Key: opPush, Value: bson.D{{Key: "claim.beats", Value: bson.D{
			{Key: opEach, Value: bson.A{now}}, {Key: opSlice, Value: -model.MaxClaimBeats},
		}}}},
	}
	res, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return false, fmt.Errorf("renew claim: %w", err)
	}
	return res.MatchedCount == 1, nil
}

// AppendClaimEvent pushes ev to claimLog, keeping the newest MaxClaimLog.
func (s *MongoStorage) AppendClaimEvent(ctx context.Context, taskID bson.ObjectID, ev model.ClaimEvent) error {
	update := bson.D{{Key: opPush, Value: bson.D{{Key: "claimLog", Value: bson.D{
		{Key: opEach, Value: bson.A{ev}}, {Key: opSlice, Value: -model.MaxClaimLog},
	}}}}}
	if _, err := s.coll.UpdateOne(ctx, scoped(ctx, bson.D{{Key: "_id", Value: taskID}}), update); err != nil {
		return fmt.Errorf("append claim event: %w", err)
	}
	return nil
}

// opPush is the Mongo $push operator, used by every log-append update here.
// Mongo update operators used by several storage files.
const (
	opPush  = "$push"
	opEach  = "$each"
	opSlice = "$slice"
)

// ClearClaimsOfActors drops every claim the given agent actors hold in the
// tenant (the tokens of an ended run) and returns the tasks it
// freed. Matched by actor id, so a claim of another run of the same task
// (a new token) is never touched, and the run's subtasks are freed too.
func (s *MongoStorage) ClearClaimsOfActors(ctx context.Context, actorIDs []string) ([]bson.ObjectID, error) {
	if len(actorIDs) == 0 {
		return nil, nil
	}
	// A run token's sessions hold claims as "<token>#<session>"; they are
	// the run's too.
	// Matched by $or on the actor id; both branches read the claim index.
	ofActors := bson.E{Key: "$or", Value: bson.A{
		bson.D{{Key: fieldClaimActor, Value: bson.D{{Key: "$in", Value: actorIDs}}}},
		bson.D{{Key: fieldClaimActor, Value: bson.D{{Key: "$regex", Value: sessionsOf(actorIDs)}}}},
	}}
	f := scoped(ctx, bson.D{ofActors, {Key: "claim.actorType", Value: "agent"}})
	cur, err := s.coll.Find(ctx, f, options.Find().SetProjection(bson.D{{Key: "_id", Value: 1}}).SetLimit(200))
	if err != nil {
		return nil, fmt.Errorf("find run claims: %w", err)
	}
	var docs []struct {
		ID bson.ObjectID `bson:"_id"`
	}
	if err = cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("decode run claims: %w", err)
	}
	freed := make([]bson.ObjectID, 0, len(docs))
	for _, d := range docs {
		one := scoped(ctx, bson.D{{Key: "_id", Value: d.ID}, ofActors})
		res, err := s.coll.UpdateOne(ctx, one, endClaim())
		if err != nil {
			return freed, fmt.Errorf("clear run claim: %w", err)
		}
		if res.ModifiedCount > 0 {
			freed = append(freed, d.ID)
		}
	}
	return freed, nil
}

// sessionsOf matches "<id>#<anything>" for the given actor ids; the ids are
// hex token ids, quoted anyway.
func sessionsOf(actorIDs []string) string {
	q := make([]string, len(actorIDs))
	for i, id := range actorIDs {
		q[i] = regexp.QuoteMeta(id)
	}
	return "^(" + strings.Join(q, "|") + ")#"
}

// TaskHolds reads, for a batch of tasks, who holds each one and which
// sessions have an open question on it (see model.Hold). One query for the
// whole batch, scoped to the tenant in ctx; a task that is not found is absent,
// a deleted one is there and held by nobody.
func (s *MongoStorage) TaskHolds(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]model.Hold, error) {
	out := make(map[bson.ObjectID]model.Hold, len(taskIDs))
	if len(taskIDs) == 0 {
		return out, nil
	}
	f, err := scopedChecked(ctx, bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: taskIDs}}}})
	if err != nil {
		return nil, err
	}
	cur, err := s.coll.Find(ctx, f, options.Find().SetProjection(project([]string{claimField, "questions", "deletedAt", "status", heldFromField, "statusHistory"}, 1)))
	if err != nil {
		return nil, fmt.Errorf("find holds: %w", err)
	}
	var docs []model.Task
	if err = cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("decode holds: %w", err)
	}
	now := utc.Now()
	for i := range docs {
		out[docs[i].ID] = model.NewHold(&docs[i], now)
	}
	return out, nil
}
