package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
)

// FindTierListRows returns key, title and status of the project's live tasks
// with the given keys. The tier calibration list page asks for one page of
// keys (100 at most), so it reads only those tasks. The project, tenant and
// area scope are the same as for EachTierRow; a key that is not found (deleted
// or another project's) is simply missing from the result.
func (s *MongoStorage) FindTierListRows(ctx context.Context, projectID bson.ObjectID, keys []string) ([]*model.Task, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	filter, err := scopedChecked(ctx, bson.D{
		{Key: "projectID", Value: projectID},
		{Key: "deletedAt", Value: nil},
		{Key: "key", Value: bson.D{{Key: "$in", Value: keys}}},
	})
	if err != nil {
		return nil, err
	}
	cur, err := s.coll.Find(ctx, filter, options.Find().SetProjection(bson.D{
		{Key: "key", Value: 1}, {Key: "title", Value: 1}, {Key: "status", Value: 1},
	}))
	if err != nil {
		return nil, fmt.Errorf("read tasks for the tier list: %w", err)
	}
	var out []*model.Task
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode tasks for the tier list: %w", err)
	}
	return out, nil
}
