package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/mg"
)

// HoldingPR returns the tenant's records, of every project, that have a pull request of
// this number or that iamhero opened one for. The repo is left to the caller.
func (s *Mongo) HoldingPR(ctx context.Context, number int) ([]model.Delivery, error) {
	which := bson.A{bson.D{{Key: "prs.number", Value: number}}, bson.D{{Key: "opened.number", Value: number}}}
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "$or", Value: which}}))
	if err != nil {
		return nil, fmt.Errorf("find records that have a pull request: %w", err)
	}
	var out []model.Delivery
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode records that have a pull request: %w", err)
	}
	return out, nil
}

// LabelTargets returns the records of all tenants with a pull request that is not merged or
// that iamhero opened, with tenant, task and pull requests only. It is for a background pass.
func (s *Mongo) LabelTargets(ctx context.Context) ([]model.Delivery, error) {
	fields := bson.D{}
	for _, f := range []string{"tenantID", "taskID", "taskKey", "projectID", "prs", "opened"} {
		fields = append(fields, bson.E{Key: f, Value: 1})
	}
	filter := bson.D{{Key: "$or", Value: bson.A{
		bson.D{{Key: "prs.state", Value: bson.D{{Key: "$in", Value: bson.A{model.PROpen, model.PRClosed}}}}},
		bson.D{{Key: "opened.0", Value: bson.D{{Key: "$exists", Value: true}}}},
	}}}
	cur, err := s.coll.Find(ctx, filter, options.Find().SetProjection(fields))
	if err != nil {
		return nil, fmt.Errorf("find records to label: %w", err)
	}
	var out []model.Delivery
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode records to label: %w", err)
	}
	return out, nil
}
