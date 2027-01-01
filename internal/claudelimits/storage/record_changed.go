package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/claudelimits"
)

type sampleSlot struct {
	profile string
	bucket  int64
}

// RecordChanged writes the changed buckets in one command. Comparing the
// stored samples leaves failed writes eligible for retry on the next hello.
func (m *Mongo) RecordChanged(ctx context.Context, tenantID string, runnerID bson.ObjectID, readings []claudelimits.Reading, now time.Time) error {
	samples := make(map[sampleSlot]*claudelimits.Sample, len(readings))
	slots := make(bson.A, 0, len(readings))
	for _, reading := range readings {
		if reading.Limits.Empty() {
			continue
		}
		sample := readingSample(tenantID, runnerID, reading, now)
		slot := sampleSlot{sample.Profile, sample.Bucket}
		if _, exists := samples[slot]; !exists {
			slots = append(slots, bson.D{{Key: "profile", Value: sample.Profile}, {Key: "bucket", Value: sample.Bucket}})
		}
		samples[slot] = &sample
	}
	if len(slots) == 0 {
		return nil
	}
	filter := bson.D{{Key: "tenantID", Value: tenantID}, {Key: "runnerID", Value: runnerID}, {Key: "$or", Value: slots}}
	cur, err := m.coll.Find(ctx, filter)
	if err != nil {
		return fmt.Errorf("read existing limit samples: %w", err)
	}
	var stored []claudelimits.Sample
	if err := cur.All(ctx, &stored); err != nil {
		return fmt.Errorf("decode existing limit samples: %w", err)
	}
	for i := range stored {
		prev := &stored[i]
		slot := sampleSlot{prev.Profile, prev.Bucket}
		if next, ok := samples[slot]; ok && sameReading(prev, next) {
			delete(samples, slot)
		}
	}
	if len(samples) == 0 {
		return nil
	}
	writes := make([]mongo.WriteModel, 0, len(samples))
	for _, sample := range samples {
		writes = append(writes, mongo.NewUpdateOneModel().SetFilter(sampleKey(sample)).
			SetUpdate(sampleUpdate(sample)).SetUpsert(true))
	}
	if _, err := m.coll.BulkWrite(ctx, writes, options.BulkWrite().SetOrdered(false)); err != nil {
		return fmt.Errorf("record changed limit samples: %w", err)
	}
	return nil
}

func readingSample(tenantID string, runnerID bson.ObjectID, reading claudelimits.Reading, now time.Time) claudelimits.Sample {
	limits := reading.Limits
	measured := limits.MeasuredAt()
	if measured.IsZero() {
		measured = now
	}
	return claudelimits.Sample{
		TenantID: tenantID, RunnerID: runnerID, Profile: reading.Profile,
		Bucket: claudelimits.BucketOf(measured), MeasuredAt: measured, ReceivedAt: now,
		Weekly: limits.Weekly, FiveHour: limits.FiveHour, Source: limits.Source, Reason: limits.Reason,
	}
}

func sampleKey(s *claudelimits.Sample) bson.D {
	return bson.D{{Key: "tenantID", Value: s.TenantID}, {Key: "runnerID", Value: s.RunnerID}, {Key: "profile", Value: s.Profile}, {Key: "bucket", Value: s.Bucket}}
}

func sampleUpdate(s *claudelimits.Sample) bson.D {
	return bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "measuredAt", Value: s.MeasuredAt}, {Key: "weekly", Value: s.Weekly},
			{Key: "fiveHour", Value: s.FiveHour}, {Key: "source", Value: s.Source}, {Key: "reason", Value: s.Reason},
		}},
		{Key: "$setOnInsert", Value: bson.D{{Key: "receivedAt", Value: s.ReceivedAt}}},
	}
}

func sameReading(prev, next *claudelimits.Sample) bool {
	return prev.Source == next.Source && prev.Reason == next.Reason &&
		sameWindow(prev.Weekly, next.Weekly) && sameWindow(prev.FiveHour, next.FiveHour)
}

func sameWindow(a, b claudelimits.Window) bool {
	if !a.Known() || !b.Known() {
		return !a.Known() && !b.Known()
	}
	if *a.Used != *b.Used || a.At.UnixMilli() != b.At.UnixMilli() {
		return false
	}
	if a.ResetsAt == nil || b.ResetsAt == nil {
		return a.ResetsAt == nil && b.ResetsAt == nil
	}
	return a.ResetsAt.UnixMilli() == b.ResetsAt.UnixMilli()
}
