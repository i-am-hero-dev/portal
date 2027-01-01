package page

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/pkg/mg"
)

// CountPageAnswers counts the Answers of the given page versions in one query.
func (s *Service) CountPageAnswers(ctx context.Context, pages []*Page) (map[bson.ObjectID]int, error) {
	counts := make(map[bson.ObjectID]int, len(pages))
	if len(pages) == 0 {
		return counts, nil
	}
	pairs := make(bson.A, 0, len(pages))
	for _, p := range pages {
		pairs = append(pairs, bson.D{{Key: fieldPageID, Value: p.ID}, {Key: fieldVersion, Value: p.Version}})
	}
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "$or", Value: pairs}, seen})
	group := bson.D{
		{Key: "_id", Value: "$" + fieldPageID},
		{Key: "count", Value: bson.D{{Key: "$sum", Value: 1}}},
	}
	cur, err := s.answerColl().Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: filter}},
		{{Key: "$group", Value: group}},
	})
	if err != nil {
		return nil, fmt.Errorf("count page answers: %w", err)
	}
	var rows []struct {
		ID    bson.ObjectID `bson:"_id"`
		Count int           `bson:"count"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode page answer counts: %w", err)
	}
	for _, row := range rows {
		counts[row.ID] = row.Count
	}
	return counts, nil
}
