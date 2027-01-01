package storage

import (
	"context"
	"fmt"
	"regexp"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// WaitingAutoMerges returns every record of the project with a PR whose
// auto-merge waits for a reason that starts with why. None is left out for their
// number: a PR that is not named here is not judged again. Only the task and the
// auto-merges are read, in the order of _id, so a record that changes meanwhile
// is not skipped. It is for background jobs, which have a tenant but no session.
func (s *Mongo) WaitingAutoMerges(ctx context.Context, projectID bson.ObjectID, why string) ([]model.Delivery, error) {
	if tenant.Get(ctx) == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	filter := mg.WithTenant(ctx, bson.D{{Key: "projectID", Value: projectID}, {Key: "autoMerges", Value: bson.D{{Key: "$elemMatch", Value: bson.D{
		{Key: "outcome", Value: model.AutoMergeWaiting}, {Key: "reason", Value: bson.D{{Key: "$regex", Value: "^" + regexp.QuoteMeta(why)}}},
	}}}}})
	cur, err := s.coll.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}).SetProjection(bson.D{{Key: "taskID", Value: 1}, {Key: "autoMerges", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find waiting auto-merges: %w", err)
	}
	var out []model.Delivery
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode waiting auto-merges: %w", err)
	}
	return out, nil
}
