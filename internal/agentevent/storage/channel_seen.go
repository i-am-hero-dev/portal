package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/mg"
)

// TouchChannel records that the session's channel process polled at at.
// It creates the session when no hook reported it yet: a runner's agent
// polls with via=channel but runs no hook, and a session the owner can
// message must exist in the list. A created session gets lastEventAt =
// at, so it shows up; later polls do not move lastEventAt (that is the
// hook's activity signal).
func (s *MongoStorage) TouchChannel(ctx context.Context, sessionID string, at time.Time) error {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}})
	update := bson.D{
		{Key: "$set", Value: bson.D{{Key: "channelSeenAt", Value: at}}},
		{Key: "$setOnInsert", Value: bson.D{{Key: "lastEventAt", Value: at}, {Key: "createdAt", Value: at}}},
	}
	if _, err := s.sessions.UpdateOne(ctx, filter, update, options.UpdateOne().SetUpsert(true)); err != nil {
		return fmt.Errorf("touch agent session channel: %w", err)
	}
	return nil
}
