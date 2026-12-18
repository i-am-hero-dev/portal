// Package storage — users_last_seen.go provides lastSeenAt persistence.
// Extracted from users.go to keep files under the 255-line limit.
package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
)

// UpdateLastSeen sets the user's lastSeenAt timestamp via a targeted $set.
// Does not modify updatedAt because lastSeenAt is a high-frequency tracking
// field that should not affect the user's "profile updated" semantics.
func (s *MongoStorage) UpdateLastSeen(ctx context.Context, userID string, timestamp time.Time) error {
	oid, err := bson.ObjectIDFromHex(userID)
	if err != nil {
		return errx.Validation("invalid user ID")
	}

	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "lastSeenAt", Value: timestamp},
		}},
	}
	result, err := s.coll.UpdateByID(ctx, oid, update)
	if err != nil {
		return fmt.Errorf("update last seen: %w", err)
	}
	if result.MatchedCount == 0 {
		return errx.NotFound("user not found")
	}
	return nil
}
