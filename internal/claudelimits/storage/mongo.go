// Package storage keeps the Claude limit samples in MongoDB
// ("claude_limit_samples").
package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/claudelimits"
	"iamhero.dev/pkg/mg"
)

var _ claudelimits.Storage = (*Mongo)(nil)

// Mongo implements claudelimits.Storage.
type Mongo struct{ coll *mongo.Collection }

// New creates the storage on the "claude_limit_samples" collection.
func New(s *mg.Session) *Mongo { return &Mongo{coll: s.Collection("claude_limit_samples")} }

// EnsureIndexes makes the key that keeps one sample per profile per bucket,
// and the TTL index that drops samples after the retention.
func (m *Mongo) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, m.coll, []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "runnerID", Value: 1}, {Key: "profile", Value: 1}, {Key: "bucket", Value: 1}},
			Options: options.Index().SetUnique(true).SetName("limit_sample_key"),
		},
		{
			Keys:    bson.D{{Key: "measuredAt", Value: 1}},
			Options: options.Index().SetExpireAfterSeconds(int32(claudelimits.Retention / time.Second)).SetName("limit_sample_ttl"),
		},
	})
	if err != nil {
		return fmt.Errorf("claude limit sample indexes: %w", err)
	}
	return nil
}

// Record upserts the sample of the bucket the reading was measured in. A
// reading with numbers is placed by the time it was measured; one with only a
// reason, by the time it arrived.
func (m *Mongo) Record(ctx context.Context, tenantID string, runnerID bson.ObjectID, profile string, l *claudelimits.Limits, now time.Time) error {
	if l.Empty() {
		return nil
	}
	at := l.MeasuredAt()
	if at.IsZero() {
		at = now
	}
	bucket := claudelimits.BucketOf(at)
	filter := bson.D{{Key: "tenantID", Value: tenantID}, {Key: "runnerID", Value: runnerID}, {Key: "profile", Value: profile}, {Key: "bucket", Value: bucket}}
	set := bson.D{
		{Key: "measuredAt", Value: at},
		{Key: "weekly", Value: l.Weekly}, {Key: "fiveHour", Value: l.FiveHour},
		{Key: "source", Value: l.Source}, {Key: "reason", Value: l.Reason},
	}
	if _, err := m.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: set}, {Key: "$setOnInsert", Value: bson.D{{Key: "receivedAt", Value: now}}}}, options.UpdateOne().SetUpsert(true)); err != nil {
		return fmt.Errorf("record limit sample: %w", err)
	}
	return nil
}

// History lists a profile's samples since a time, oldest first, in the
// runner's own tenant only.
func (m *Mongo) History(ctx context.Context, tenantID string, runnerID bson.ObjectID, profile string, since time.Time) ([]claudelimits.Sample, error) {
	filter := bson.D{
		{Key: "tenantID", Value: tenantID}, {Key: "runnerID", Value: runnerID}, {Key: "profile", Value: profile},
		{Key: "measuredAt", Value: bson.D{{Key: "$gte", Value: since}}},
	}
	cur, err := m.coll.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "measuredAt", Value: 1}}).SetLimit(6000))
	if err != nil {
		return nil, fmt.Errorf("list limit samples: %w", err)
	}
	var out []claudelimits.Sample
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("read limit samples: %w", err)
	}
	return out, nil
}
