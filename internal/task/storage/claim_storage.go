// Package storage — claim_storage.go sets and clears agent claims atomically.
package storage

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// SetClaim writes the claim only if nobody else holds an active one; the
// condition is part of the update filter, so two agents racing for the same
// task cannot both win.
func (s *MongoStorage) SetClaim(ctx context.Context, taskID bson.ObjectID, claim *model.Claim, now time.Time) (bool, error) {
	filter := scoped(ctx, bson.D{
		{Key: "_id", Value: taskID},
		{Key: "deletedAt", Value: nil},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: "claim", Value: nil}},
			bson.D{{Key: "claim.expiresAt", Value: bson.D{{Key: "$lte", Value: now}}}},
			bson.D{{Key: "claim.actorID", Value: claim.ActorID}},
		}},
	})
	res, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: "claim", Value: claim}}}})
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
			bson.D{{Key: "claim.actorID", Value: actorID}},
			bson.D{{Key: "claim.ownerID", Value: ownerMatch(ownerID)}},
		}})
	}
	res, err := s.coll.UpdateOne(ctx, scoped(ctx, f), bson.D{{Key: "$unset", Value: bson.D{{Key: "claim", Value: ""}}}})
	if err != nil {
		return fmt.Errorf("clear claim: %w", err)
	}
	if res.MatchedCount == 0 {
		if _, err := s.FindByID(ctx, taskID); err != nil {
			return err
		}
		return task.ErrClaimNotHeld
	}
	return nil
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
	})
	update := bson.D{
		{Key: "$set", Value: bson.D{{Key: "claim.expiresAt", Value: until}}},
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
// tenant (HERO-288: the tokens of an ended run) and returns the tasks it
// freed. Matched by actor id, so a claim of another run of the same task
// (a new token) is never touched, and the run's subtasks are freed too.
func (s *MongoStorage) ClearClaimsOfActors(ctx context.Context, actorIDs []string) ([]bson.ObjectID, error) {
	if len(actorIDs) == 0 {
		return nil, nil
	}
	// A run token's sessions hold claims as "<token>#<session>"; they are
	// the run's too.
	// Matched by $or on claim.actorID; the regex is not indexed, which is
	// fine for the few claims a tenant holds.
	ofActors := bson.E{Key: "$or", Value: bson.A{
		bson.D{{Key: "claim.actorID", Value: bson.D{{Key: "$in", Value: actorIDs}}}},
		bson.D{{Key: "claim.actorID", Value: bson.D{{Key: "$regex", Value: sessionsOf(actorIDs)}}}},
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
		res, err := s.coll.UpdateOne(ctx, one, bson.D{{Key: "$unset", Value: bson.D{{Key: "claim", Value: ""}}}})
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
