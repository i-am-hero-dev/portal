package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// MarkHadSecrets records that the run's lease carried run secrets (HERO-267).
func (s *RunStorage) MarkHadSecrets(ctx context.Context, tenantID string, runID bson.ObjectID) error {
	return s.Set(ctx, tenantID, runID, bson.D{{Key: "hadSecrets", Value: true}})
}

// TaskHadSecrets reports whether any run of the task got secrets: the
// webhook dispatcher then sends the task's events with ids only. Uses the
// tenantID+taskID index.
func (s *RunStorage) TaskHadSecrets(ctx context.Context, tenantID string, taskID bson.ObjectID) (bool, error) {
	n, err := s.coll.CountDocuments(ctx, bson.D{
		{Key: "tenantID", Value: tenantID}, {Key: "taskID", Value: taskID}, {Key: "hadSecrets", Value: true},
	})
	if err != nil {
		return false, fmt.Errorf("count secret runs: %w", err)
	}
	return n > 0, nil
}

// RunHadSecrets reports whether the run's lease carried run secrets
// (HERO-290: such a run may not create tasks through MCP).
func (s *RunStorage) RunHadSecrets(ctx context.Context, tenantID, runID string) (bool, error) {
	id, err := bson.ObjectIDFromHex(runID)
	if err != nil {
		return false, fmt.Errorf("run id: %w", err)
	}
	n, err := s.coll.CountDocuments(ctx, bson.D{{Key: "tenantID", Value: tenantID}, {Key: "_id", Value: id}, {Key: "hadSecrets", Value: true}})
	if err != nil {
		return false, fmt.Errorf("count secret run: %w", err)
	}
	return n > 0, nil
}
