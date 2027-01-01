package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// OpenedByHand looks for a take-over of this session that did open it.
func (s *RunStorage) OpenedByHand(ctx context.Context, tenantID string, taskID bson.ObjectID, session string) (bool, error) {
	n, err := s.coll.CountDocuments(ctx, bson.D{
		{Key: "tenantID", Value: tenantID},
		{Key: "taskID", Value: taskID},
		{Key: "resumeSession", Value: session},
		{Key: "openedByHand", Value: true},
	}, options.Count().SetLimit(1))
	if err != nil {
		return false, fmt.Errorf("find take-overs of a session: %w", err)
	}
	return n > 0, nil
}
