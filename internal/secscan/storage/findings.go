package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/rules"
	"iamhero.dev/pkg/tenant"
)

// AddFindings implements secscan.Store.
func (s *Mongo) AddFindings(ctx context.Context, found []model.Finding) error {
	if len(found) == 0 {
		return nil
	}
	docs := make([]any, len(found))
	for i := range found {
		f := found[i]
		// Waits in the same insert: a scan that fails or moves on later loses no task.
		f.ID, f.TenantID, f.Waits = bson.NewObjectID(), tenant.MustGet(ctx), true
		// In the same insert too, so a finding that is stored already never starts to hold.
		f.Hold, f.HoldID, f.HoldLookAt = "", nil, nil
		if rules.Holds(f.Rule, f.Model) {
			f.Hold, f.HoldLookAt = model.HoldPending, &found[i].FoundAt
		}
		docs[i] = f
	}
	_, err := s.findings.InsertMany(ctx, docs, options.InsertMany().SetOrdered(false))
	if err != nil && !onlyDuplicates(err) {
		return fmt.Errorf("store findings: %w", err)
	}
	return nil
}

// onlyDuplicates: every write that failed met a finding that is stored already.
func onlyDuplicates(err error) bool {
	var bulk mongo.BulkWriteException
	if !errors.As(err, &bulk) || bulk.WriteConcernError != nil || len(bulk.WriteErrors) == 0 {
		return false
	}
	for i := range bulk.WriteErrors {
		if !mongo.IsDuplicateKeyError(bulk.WriteErrors[i].WriteError) {
			return false
		}
	}
	return true
}

// Findings implements secscan.Store.
func (s *Mongo) Findings(ctx context.Context, projectID bson.ObjectID, limit int) ([]model.Finding, int, error) {
	total, err := s.findings.CountDocuments(ctx, ofProject(ctx, projectID))
	if err != nil {
		return nil, 0, fmt.Errorf("count findings: %w", err)
	}
	cur, err := s.findings.Find(ctx, ofProject(ctx, projectID),
		options.Find().SetSort(bson.D{{Key: fieldFound, Value: -1}, {Key: "_id", Value: -1}}).SetLimit(int64(limit)))
	if err != nil {
		return nil, 0, fmt.Errorf("find findings: %w", err)
	}
	var out []model.Finding
	if err = cur.All(ctx, &out); err != nil {
		return nil, 0, fmt.Errorf("decode findings: %w", err)
	}
	return out, int(total), nil
}
