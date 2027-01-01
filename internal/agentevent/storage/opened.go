package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/pkg/mg"
)

// MarkOpened implements agentevent.Storage. One update takes the try and says it is not
// done, so that a hub that stops in the middle leaves a session that is asked again.
func (s *MongoStorage) MarkOpened(ctx context.Context, sessionID string, projectID bson.ObjectID, at time.Time) (bool, error) {
	free := bson.A{
		bson.D{{Key: "openedAt", Value: nil}},
		bson.D{{Key: "openPending", Value: projectID}, {Key: "openTriedAt", Value: bson.D{{Key: "$lte", Value: at.Add(-agentevent.OpenRetry)}}}},
	}
	res, err := s.sessions.UpdateOne(ctx,
		mg.MustWithOwner(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}, {Key: "$and", Value: bson.A{bson.D{{Key: "$or", Value: free}}}}}),
		mongo.Pipeline{{{Key: "$set", Value: bson.D{
			{Key: "openedAt", Value: bson.D{{Key: "$ifNull", Value: bson.A{"$openedAt", at}}}},
			{Key: "openPending", Value: projectID}, {Key: "openTriedAt", Value: at},
		}}}})
	if err != nil {
		return false, fmt.Errorf("mark a new session: %w", err)
	}
	return res.ModifiedCount > 0, nil
}

// OpenedDone implements agentevent.Storage.
func (s *MongoStorage) OpenedDone(ctx context.Context, sessionID string) error {
	_, err := s.sessions.UpdateOne(ctx,
		mg.MustWithOwner(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}}),
		bson.M{"$unset": bson.M{"openPending": "", "openTriedAt": ""}})
	if err != nil {
		return fmt.Errorf("note a new session as done: %w", err)
	}
	return nil
}
