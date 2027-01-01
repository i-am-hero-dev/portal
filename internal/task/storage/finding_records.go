package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

func (s *MongoStorage) findings() *mongo.Collection {
	return s.coll.Database().Collection("review_findings")
}

func (s *MongoStorage) ensureFindings(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.findings(), []mongo.IndexModel{{
		Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1}, {Key: "key", Value: 1}},
		Options: options.Index().SetUnique(true),
	}})
	if err != nil {
		return fmt.Errorf("index review findings: %w", err)
	}
	return nil
}

func (s *MongoStorage) Findings(ctx context.Context, project bson.ObjectID, keys []string, review model.FindingReview) (map[string]model.FindingRecord, error) {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "projectID", Value: project}, {Key: "key", Value: bson.M{"$in": keys}}})
	opts := options.Find()
	if review.Verdict != "" {
		match := bson.M{"source": review.Source, "verdict": review.Verdict}
		opts.SetProjection(bson.M{"key": 1, "marker": 1, "destination": 1, "reviews": bson.M{"$elemMatch": match}})
	}
	cur, err := s.findings().Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("read review findings: %w", err)
	}
	var rows []model.FindingRecord
	if err = cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode review findings: %w", err)
	}
	out := map[string]model.FindingRecord{}
	for _, r := range rows {
		out[r.Key] = r
	}
	return out, nil
}

// WriteFindings reports a lost race even if other rows of the batch succeeded.
// The next read sees those rows and the task's unique filedPoints markers.
func (s *MongoStorage) WriteFindings(ctx context.Context, project bson.ObjectID, changes []model.FindingWrite) (bool, error) {
	if len(changes) == 0 {
		return true, nil
	}
	var ops []mongo.WriteModel
	for _, c := range changes {
		filter := bson.D{{Key: "projectID", Value: project}, {Key: "key", Value: c.Key}, {Key: "marker", Value: c.Previous}}
		set := bson.M{"marker": c.Review.Marker, "destination": c.Destination}
		update := bson.M{"$set": set, "$addToSet": bson.M{"reviews": c.Review}}
		ops = append(ops, mongo.NewUpdateOneModel().SetFilter(mg.MustWithTenant(ctx, filter)).SetUpsert(c.Previous == "").SetUpdate(update))
	}
	res, err := s.findings().BulkWrite(ctx, ops, options.BulkWrite().SetOrdered(false))
	if mongo.IsDuplicateKeyError(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store review findings: %w", err)
	}
	return res.MatchedCount+res.UpsertedCount == int64(len(changes)), nil
}
