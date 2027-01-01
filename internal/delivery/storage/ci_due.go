package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/delivery/model"
)

// CIDueAnywhere returns the records of all tenants with a pull request whose result was due
// from the time from on and before the time to, with tenant, task and pull requests only.
// It is for a schedule of the waiter, not for a request.
func (s *Mongo) CIDueAnywhere(ctx context.Context, from, to time.Time) ([]model.Delivery, error) {
	at := bson.D{{Key: "ciDue.at", Value: bson.D{{Key: "$gte", Value: from}, {Key: "$lt", Value: to}}}}
	fields := bson.D{}
	for _, f := range []string{"tenantID", "taskID", "taskKey", "prs"} {
		fields = append(fields, bson.E{Key: f, Value: 1})
	}
	cur, err := s.coll.Find(ctx, bson.D{{Key: "prs", Value: bson.D{{Key: "$elemMatch", Value: at}}}}, options.Find().SetProjection(fields))
	if err != nil {
		return nil, fmt.Errorf("find records with a result that is due: %w", err)
	}
	var out []model.Delivery
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode records with a result that is due: %w", err)
	}
	return out, nil
}
