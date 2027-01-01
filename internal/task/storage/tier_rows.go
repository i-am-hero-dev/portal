package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
)

// EachTierRow calls fn for every live task of the project, subtasks included,
// with only the fields the tier calibration needs (id, key, status, tier).
// It streams the cursor, so a large project is read one batch at a time and
// never held whole in memory. fn returning an error stops the read.
func (s *MongoStorage) EachTierRow(ctx context.Context, projectID bson.ObjectID, fn func(*model.Task) error) error {
	filter, err := scopedChecked(ctx, bson.D{
		{Key: "projectID", Value: projectID},
		{Key: "deletedAt", Value: nil},
	})
	if err != nil {
		return err
	}
	opt := options.Find().SetProjection(bson.D{
		{Key: "key", Value: 1}, {Key: "status", Value: 1}, {Key: "tier", Value: 1},
	})
	cur, err := s.coll.Find(ctx, filter, opt)
	if err != nil {
		return fmt.Errorf("read tasks for tier calibration: %w", err)
	}
	defer cur.Close(ctx) //nolint:errcheck // nothing to do about a failed close after the read
	for cur.Next(ctx) {
		var t model.Task
		if err = cur.Decode(&t); err != nil {
			return fmt.Errorf("decode task: %w", err)
		}
		if err = fn(&t); err != nil {
			return err
		}
	}
	return cur.Err()
}
