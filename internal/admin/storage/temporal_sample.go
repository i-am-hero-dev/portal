package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/admin/model"
)

var sampleKey = bson.D{{Key: "_id", Value: "temporal"}}

// TemporalSample reads one installation-wide health observation by primary key.
// A fresh install without a sample returns the zero observation.
func (m *Mongo) TemporalSample(ctx context.Context) (model.TemporalSample, error) {
	var sample model.TemporalSample
	err := m.temporalSamples.FindOne(ctx, sampleKey).Decode(&sample)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return model.TemporalSample{}, fmt.Errorf("read Temporal health sample: %w", err)
	}
	return sample, nil
}

// SaveTemporalSample replaces the observation. Only the background worker
// writes it. An older overlapping retry cannot replace a newer sample.
func (m *Mongo) SaveTemporalSample(ctx context.Context, sample model.TemporalSample) error {
	filter := bson.D{
		sampleKey[0],
		{Key: "at", Value: bson.D{{Key: "$lte", Value: sample.At}}},
	}
	_, err := m.temporalSamples.ReplaceOne(ctx, filter, sample, options.Replace().SetUpsert(true))
	if err != nil && !mongo.IsDuplicateKeyError(err) {
		return fmt.Errorf("store Temporal health sample: %w", err)
	}
	return nil
}
