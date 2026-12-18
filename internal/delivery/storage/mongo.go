// Package storage keeps delivery records in MongoDB (task_deliveries).
package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

var _ delivery.Storage = (*Mongo)(nil)

// Mongo is the MongoDB storage of delivery records.
type Mongo struct{ coll *mongo.Collection }

// New creates the storage on the session's database.
func New(ses *mg.Session) *Mongo { return &Mongo{coll: ses.Collection("task_deliveries")} }

// EnsureIndexes: one record per task of a tenant.
func (s *Mongo) EnsureIndexes(ctx context.Context) error {
	idx := []mongo.IndexModel{{
		Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}},
		Options: options.Index().SetUnique(true),
	}, {
		// deploy markers look records up by released commit (HERO-100)
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "commits.sha", Value: 1}},
	}}
	if _, err := mg.EnsureIndexes(ctx, s.coll, idx); err != nil {
		return fmt.Errorf("ensure delivery indexes: %w", err)
	}
	return nil
}

// Find returns the task's record in the tenant of ctx.
func (s *Mongo) Find(ctx context.Context, taskID bson.ObjectID) (*model.Delivery, error) {
	if tenant.Get(ctx) == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	var d model.Delivery
	err := s.coll.FindOne(ctx, mg.WithTenant(ctx, bson.D{{Key: "taskID", Value: taskID}})).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, delivery.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find delivery: %w", err)
	}
	return &d, nil
}

// Save replaces the task's record, creating it on first write. Records are
// read-modify-written by the service; two GitHub deliveries for one task at
// the same instant could lose one update, which the next event repairs.
func (s *Mongo) Save(ctx context.Context, d *model.Delivery) error {
	if d.TenantID = tenant.Get(ctx); d.TenantID == "" {
		return errx.Unauthorized("no tenant in the context")
	}
	filter := bson.D{{Key: "tenantID", Value: d.TenantID}, {Key: "taskID", Value: d.TaskID}}
	doc := *d
	doc.ID = bson.ObjectID{} // let the stored _id stay; omitempty drops it
	if _, err := s.coll.ReplaceOne(ctx, filter, &doc, options.Replace().SetUpsert(true)); err != nil {
		return fmt.Errorf("save delivery: %w", err)
	}
	return nil
}

// WithCommits finds the tenant's records holding any of the shas.
func (s *Mongo) WithCommits(ctx context.Context, shas []string) ([]model.Delivery, error) {
	if len(shas) == 0 {
		return nil, nil
	}
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "commits.sha", Value: bson.D{{Key: "$in", Value: shas}}}})
	cur, err := s.coll.Find(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("find deliveries by commit: %w", err)
	}
	var out []model.Delivery
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode deliveries: %w", err)
	}
	return out, nil
}

// ByTasks finds the records of the given tasks in the tenant of ctx with one
// query (the (tenantID, taskID) index serves it), so a list page does not
// query per row.
func (s *Mongo) ByTasks(ctx context.Context, taskIDs []bson.ObjectID) ([]model.Delivery, error) {
	if len(taskIDs) == 0 {
		return nil, nil
	}
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "taskID", Value: bson.D{{Key: "$in", Value: taskIDs}}}})
	cur, err := s.coll.Find(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("find deliveries by tasks: %w", err)
	}
	var out []model.Delivery
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode deliveries: %w", err)
	}
	return out, nil
}
