package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/mg"
)

// HasPRs reports whether a task of the project ever had a pull request, in any state.
func (s *Mongo) HasPRs(ctx context.Context, projectID bson.ObjectID) (bool, error) {
	exists := bson.D{{Key: "$exists", Value: true}}
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "projectID", Value: projectID},
		{Key: "$or", Value: bson.A{bson.D{{Key: "prs.0", Value: exists}}, bson.D{{Key: "opened.0", Value: exists}}}},
	})
	// The newest first: in a project that has them, one of the last records does.
	err := s.coll.FindOne(ctx, filter, options.FindOne().SetSort(bson.D{{Key: "updatedAt", Value: -1}}).SetProjection(bson.D{{Key: "_id", Value: 1}})).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("look for a pull request of the project: %w", err)
	}
	return true, nil
}
