package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/mg"
)

const (
	weekCountsCollection = "runner_session_weeks"
	stallsCollection     = "agent_stalls"
	fieldWeek            = "week"
)

// WeekCountStorage keeps the weekly counts of runner-hosted sessions. The
// waiter counts; the Sessions page only reads the few stored rows.
type WeekCountStorage struct {
	weeks, runs, stalls *mongo.Collection
}

// NewWeekCountStorage creates the storage.
func NewWeekCountStorage(s *mg.Session) *WeekCountStorage {
	return &WeekCountStorage{weeks: s.Collection(weekCountsCollection), runs: s.Collection("agent_runs"), stalls: s.Collection(stallsCollection)}
}

// EnsureIndexes: one row per tenant and week, and the two lookups of Recount.
func (s *WeekCountStorage) EnsureIndexes(ctx context.Context) error {
	for _, x := range []struct {
		coll *mongo.Collection
		idx  mongo.IndexModel
	}{
		{s.weeks, mongo.IndexModel{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldWeek, Value: -1}}, Options: options.Index().SetUnique(true)}},
		{s.runs, mongo.IndexModel{Keys: bson.D{{Key: "pipeline", Value: 1}, {Key: fieldCreatedAt, Value: 1}}}},
		{s.stalls, mongo.IndexModel{Keys: bson.D{{Key: sessionRunField, Value: 1}}, Options: options.Index().SetSparse(true)}},
	} {
		if _, err := mg.EnsureIndexes(ctx, x.coll, []mongo.IndexModel{x.idx}); err != nil {
			return fmt.Errorf("ensure week count indexes: %w", err)
		}
	}
	return nil
}

// Recount counts the weeks from since on again, for every tenant, and replaces
// their rows. Cross-tenant on purpose: it runs in the waiter, without a session. A
// run that no machine took was never a session, so it is left out.
func (s *WeekCountStorage) Recount(ctx context.Context, since time.Time) error {
	one := func(cond any) bson.M { return bson.M{"$sum": bson.M{"$cond": bson.A{cond, 1, 0}}} }
	cur, err := s.runs.Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: bson.M{
			"pipeline":         bson.M{"$in": bson.A{model.SessionPipeline, model.CodexPipeline}},
			fieldCreatedAt:     bson.M{"$gte": since},
			sessionRunnerField: bson.M{"$ne": nil},
		}}},
		{{Key: "$lookup", Value: bson.M{
			"from": stallsCollection, "localField": "_id", "foreignField": sessionRunField, "as": "stalls",
			// A lost keeper and a stop that fails are alerts too, not stalls.
			"pipeline": bson.A{bson.M{"$match": bson.M{"recovery": nil}}, bson.M{"$limit": 1}, bson.M{"$project": bson.M{"_id": 1}}},
		}}},
		{{Key: "$group", Value: bson.M{
			"_id":      bson.M{"tenantID": "$tenantID", fieldWeek: bson.M{"$dateTrunc": bson.M{"date": "$" + fieldCreatedAt, "unit": "week", "startOfWeek": "monday"}}},
			"sessions": bson.M{"$sum": 1},
			"failed":   one(endedFailed()),
			"retried":  one(bson.M{"$gt": bson.A{"$keeperRetries", 0}}),
			"stalled":  one(bson.M{"$gt": bson.A{bson.M{"$size": "$stalls"}, 0}}),
		}}},
		{{Key: "$project", Value: bson.M{"_id": 0, "tenantID": "$_id.tenantID", fieldWeek: "$_id.week", "sessions": 1, "failed": 1, "retried": 1, "stalled": 1}}},
		{{Key: "$merge", Value: bson.M{"into": weekCountsCollection, "on": bson.A{"tenantID", fieldWeek}, "whenMatched": "merge"}}},
	})
	if err != nil {
		return fmt.Errorf("count runner sessions by week: %w", err)
	}
	if err := cur.Close(ctx); err != nil {
		return fmt.Errorf("close week counts: %w", err)
	}
	return nil
}

// endedFailed is what the task page shows as failed: the state itself, and a
// session that is over with an error code or whose agent never started. One
// that the owner stopped also ends with a code, but did not fail.
func endedFailed() bson.M {
	state := "$" + fieldState
	return bson.M{"$or": bson.A{
		bson.M{"$eq": bson.A{state, model.RunFailed}},
		bson.M{"$and": bson.A{
			bson.M{"$ne": bson.A{"$cancelRequested", true}},
			bson.M{"$in": bson.A{state, bson.A{model.RunExited, model.RunCleaned}}},
			bson.M{"$or": bson.A{
				bson.M{"$gt": bson.A{bson.M{"$abs": "$exitCode"}, 0}}, // no code: null, which is not above 0
				bson.M{"$eq": bson.A{bson.M{"$indexOfBytes": bson.A{"$reason", model.CouldNotStart}}, 0}},
			}},
		}},
	}}
}

// WeeksSince returns the stored weeks of the session's tenant from since on.
func (s *WeekCountStorage) WeeksSince(ctx context.Context, since time.Time) ([]model.WeekCount, error) {
	cur, err := s.weeks.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldWeek, Value: bson.D{{Key: "$gte", Value: since}}}}))
	if err != nil {
		return nil, fmt.Errorf("find week counts: %w", err)
	}
	var out []model.WeekCount
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode week counts: %w", err)
	}
	return out, nil
}
