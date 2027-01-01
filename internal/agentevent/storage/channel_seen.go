package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/mg"
)

// TouchChannel records that the session's channel process polled at at.
// It creates the session when no hook reported it yet: a runner's agent
// polls with via=channel but runs no hook, and a session the owner can
// message must exist in the list. A created session gets lastEventAt =
// at, so it shows up; later polls do not move lastEventAt (that is the
// hook's activity signal).
func (s *MongoStorage) TouchChannel(ctx context.Context, sessionID string, at time.Time) error {
	update := bson.D{
		{Key: "$set", Value: bson.D{{Key: "channelSeenAt", Value: at}, {Key: "ownerID", Value: mg.OwnerOf(ctx)}}},
		{Key: "$setOnInsert", Value: bson.D{{Key: "lastEventAt", Value: at}, {Key: "createdAt", Value: at}}},
	}
	if err := s.upsertSession(ctx, sessionID, update); err != nil {
		return fmt.Errorf("touch agent session channel: %w", err)
	}
	return nil
}

// TouchChannels refreshes a runner poll in one update. Unlike the standalone
// channel endpoint, the runner cannot register sessions by polling.
func (s *MongoStorage) TouchChannels(ctx context.Context, ids []string, at time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	filter := mg.MustWithOwner(ctx, bson.D{{Key: fieldSessionID, Value: bson.M{"$in": ids}}})
	if _, err := s.sessions.UpdateMany(ctx, filter, bson.M{"$set": bson.M{"channelSeenAt": at}}); err != nil {
		return fmt.Errorf("touch runner channels: %w", err)
	}
	return nil
}
