package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/delivery/model"
)

// WithPRsAnywhere returns the records of all tenants that have a pull request, with
// tenant, task and pull requests only. It is for a start of the hub, not for a request.
func (s *Mongo) WithPRsAnywhere(ctx context.Context) ([]model.Delivery, error) {
	fields := bson.D{}
	for _, f := range []string{"tenantID", "taskID", "taskKey", "projectID", "prs"} {
		fields = append(fields, bson.E{Key: f, Value: 1})
	}
	cur, err := s.coll.Find(ctx, bson.D{{Key: "prs.0", Value: bson.D{{Key: "$exists", Value: true}}}}, options.Find().SetProjection(fields))
	if err != nil {
		return nil, fmt.Errorf("find records with a pull request: %w", err)
	}
	var out []model.Delivery
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode records with a pull request: %w", err)
	}
	return out, nil
}
