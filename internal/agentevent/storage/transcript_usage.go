package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
)

// UsageBySessions reads only the usage entries of the sessions, one query:
// the turns are never loaded, so summing a task's tokens stays cheap. Only the
// answers inside within are sent back; the coverage fields are the session's.
// What a shared task cost is shared, so every member's sessions count.
func (s *MongoStorage) UsageBySessions(ctx context.Context, ids []string, within model.UsageRange) ([]model.SessionUsage, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return s.usageOf(ctx, ids, bson.E{Key: "usage", Value: usageWithin(within)})
}

// CoverageBySessions is UsageBySessions without the answers: what part of each
// session has usage. No answer is sent back or decoded.
func (s *MongoStorage) CoverageBySessions(ctx context.Context, ids []string) ([]model.SessionUsage, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return s.usageOf(ctx, ids)
}

func (s *MongoStorage) usageOf(ctx context.Context, ids []string, more ...bson.E) ([]model.SessionUsage, error) {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: fieldSessionID, Value: bson.D{{Key: "$in", Value: ids}}}})
	proj := append(bson.D{
		{Key: "sessionID", Value: 1}, {Key: "usageKnown", Value: 1},
		{Key: "usageFrom", Value: 1}, {Key: "usageThrough", Value: 1}, {Key: "lastAt", Value: 1}, {Key: "updatedAt", Value: 1},
	}, more...)
	cur, err := s.transcripts.Find(ctx, filter, options.Find().SetProjection(proj))
	if err != nil {
		return nil, fmt.Errorf("find session usage: %w", err)
	}
	var docs []model.Transcript
	if err := cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("decode session usage: %w", err)
	}
	out := make([]model.SessionUsage, 0, len(docs))
	for i := range docs {
		d := &docs[i]
		out = append(out, model.SessionUsage{
			SessionID: d.SessionID, Known: d.UsageKnown, Usage: d.Usage,
			From: d.UsageFrom, Through: d.UsageThrough, LastAt: d.LastAt, UpdatedAt: d.UpdatedAt,
		})
	}
	return out, nil
}

// usageWithin projects the usage entries of the range. A transcript without
// usage keeps none.
func usageWithin(r model.UsageRange) bson.D {
	cond := bson.A{bson.D{{Key: "$gte", Value: bson.A{"$$u.at", r.From}}}}
	if r.To != nil {
		cond = append(cond, bson.D{{Key: "$lte", Value: bson.A{"$$u.at", *r.To}}})
	}
	return bson.D{{Key: "$filter", Value: bson.D{
		{Key: "input", Value: bson.D{{Key: "$ifNull", Value: bson.A{"$usage", bson.A{}}}}},
		{Key: "as", Value: "u"},
		{Key: "cond", Value: bson.D{{Key: "$and", Value: cond}}},
	}}}
}
