package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentevent/model"
)

// UsageChanged lists the sessions with usage written from one moment to
// another, both included, oldest first; a zero until is "up to now". Cross-tenant on purpose: the waiter sums spend by hour for
// everybody. Only ids and times are read.
func (s *MongoStorage) UsageChanged(ctx context.Context, from, until time.Time) ([]model.ChangedSession, error) {
	written := bson.D{{Key: "$gte", Value: from}}
	if !until.IsZero() {
		written = append(written, bson.E{Key: "$lte", Value: until})
	}
	cur, err := s.transcripts.Find(ctx,
		bson.D{{Key: "updatedAt", Value: written}, {Key: "usageKnown", Value: true}},
		options.Find().SetSort(bson.D{{Key: "updatedAt", Value: 1}}).
			SetProjection(bson.D{{Key: "_id", Value: 0}, {Key: "tenantID", Value: 1}, {Key: fieldSessionID, Value: 1}, {Key: "updatedAt", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find changed usage: %w", err)
	}
	var out []model.ChangedSession
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode changed usage: %w", err)
	}
	return out, nil
}

// HoursOfSession is the session's spend by task and hour, for the tenant of
// ctx and whoever ran the session: what a shared task cost is shared.
func (s *MongoStorage) HoursOfSession(ctx context.Context, sessionID string) ([]model.TaskHour, error) {
	ivs, err := s.findAllIntervals(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}})
	if err != nil || len(ivs) == 0 {
		return nil, err
	}
	ivs = model.PaidOnce(ivs)
	use, err := s.UsageBySessions(ctx, []string{sessionID}, model.RangeOf(ivs))
	if err != nil || len(use) == 0 {
		return nil, err
	}
	return model.UsageByHour(use[0].Usage, ivs), nil
}
