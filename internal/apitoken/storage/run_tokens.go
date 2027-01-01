package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// RevokeRun revokes the run's tokens of tenantID.
func (s *MongoStorage) RevokeRun(ctx context.Context, tenantID, runID string, at time.Time) error {
	_, err := s.coll.UpdateMany(ctx,
		// only tokens issued up to at: a requeued run can be leased again at once,
		// and the new runner's fresh token must survive (HERO-180 review)
		bson.D{{Key: "tenantID", Value: tenantID}, {Key: fieldRunID, Value: runID}, {Key: fieldRevokedAt, Value: nil},
			{Key: "createdAt", Value: bson.D{{Key: "$lte", Value: at}}}},
		bson.D{{Key: "$set", Value: bson.D{{Key: fieldRevokedAt, Value: at}}}})
	if err != nil {
		return fmt.Errorf("revoke run tokens: %w", err)
	}
	return nil
}

// ExtendRun moves the end of the run's live tokens to until, never closer.
func (s *MongoStorage) ExtendRun(ctx context.Context, tenantID, runID string, now, until time.Time) error {
	_, err := s.coll.UpdateMany(ctx,
		bson.D{{Key: "tenantID", Value: tenantID}, {Key: fieldRunID, Value: runID}, {Key: fieldRevokedAt, Value: nil},
			{Key: "expiresAt", Value: bson.D{{Key: "$gt", Value: now}}}},
		bson.D{{Key: "$max", Value: bson.D{{Key: "expiresAt", Value: until}}}})
	if err != nil {
		return fmt.Errorf("extend run tokens: %w", err)
	}
	return nil
}
