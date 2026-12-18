// Package storage — link_queries.go finds tasks by the normalised key of
// their links (links.key, see model.LinkKey).
package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

var _ task.LinkStorage = (*MongoStorage)(nil)

// linkTaskFilter selects live tasks (not deleted, not cancelled: cancelled
// work is dropped, same as the subtask counters) with a link in keys. It
// starts from scoped(), so another tenant's tasks and tasks outside an
// area-limited token's areas never match.
func linkTaskFilter(ctx context.Context, keys []string) bson.D {
	return scoped(ctx, bson.D{
		{Key: "links.key", Value: bson.D{{Key: "$in", Value: keys}}},
		{Key: "deletedAt", Value: nil},
		{Key: "status", Value: bson.D{{Key: "$ne", Value: model.StatusCancelled}}},
	})
}

// FindByLinkKey returns the tasks whose links include key, newest first.
func (s *MongoStorage) FindByLinkKey(ctx context.Context, key string, limit int) ([]*model.Task, error) {
	cur, err := s.coll.Find(ctx, linkTaskFilter(ctx, []string{key}),
		options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(int64(limit)))
	if err != nil {
		return nil, fmt.Errorf("find tasks by link: %w", err)
	}
	out := make([]*model.Task, 0)
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode tasks by link: %w", err)
	}
	return out, nil
}

// CountByLinkKeys counts tasks per link key in one aggregate. A task that
// holds the same key twice (two URLs that normalise alike) counts once: the
// group collects task IDs in a set.
func (s *MongoStorage) CountByLinkKeys(ctx context.Context, keys []string) (map[string]int, error) {
	pipeline := bson.A{
		bson.D{{Key: "$match", Value: linkTaskFilter(ctx, keys)}},
		bson.D{{Key: "$unwind", Value: "$links"}},
		// $unwind yields every link of the matched tasks; keep only wanted keys.
		bson.D{{Key: "$match", Value: bson.D{{Key: "links.key", Value: bson.D{{Key: "$in", Value: keys}}}}}},
		bson.D{{Key: "$group", Value: bson.D{
			{Key: "_id", Value: "$links.key"},
			{Key: "tasks", Value: bson.D{{Key: "$addToSet", Value: "$_id"}}},
		}}},
	}
	cur, err := s.coll.Aggregate(ctx, pipeline)
	if err != nil {
		return nil, fmt.Errorf("count tasks by link: %w", err)
	}
	var rows []struct {
		Key   string          `bson:"_id"`
		Tasks []bson.ObjectID `bson:"tasks"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode link counts: %w", err)
	}
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[r.Key] = len(r.Tasks)
	}
	return out, nil
}
