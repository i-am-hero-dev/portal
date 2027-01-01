package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/mg"
)

// Undeployed returns the project's records that are merged (a commit on the
// default branch or a merged PR) and not live in env: no deploy there, or a
// merge after the last one (HERO-102, HERO-293). Newest first, at most 100.
func (s *Mongo) Undeployed(ctx context.Context, projectID bson.ObjectID, env string) ([]model.Delivery, error) {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "projectID", Value: projectID},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: "commits.onDefault", Value: true}},
			// merged into the default branch: a base is kept only for another one
			bson.D{{Key: "prs", Value: bson.D{{Key: "$elemMatch", Value: bson.D{{Key: "state", Value: model.PRMerged}, {Key: "base", Value: nil}}}}}},
		}},
	})
	// "Merged after the last deploy" compares times inside one record, so the
	// live check is done here on the merged records, not in the query.
	cur, err := s.coll.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "updatedAt", Value: -1}}).SetLimit(500))
	if err != nil {
		return nil, fmt.Errorf("find undeployed: %w", err)
	}
	var merged []model.Delivery
	if err := cur.All(ctx, &merged); err != nil {
		return nil, fmt.Errorf("decode undeployed: %w", err)
	}
	out := make([]model.Delivery, 0, len(merged))
	for i := range merged {
		if !merged[i].LiveIn(env) && len(out) < 100 {
			out = append(out, merged[i])
		}
	}
	return out, nil
}
