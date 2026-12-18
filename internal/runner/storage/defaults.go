package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// ErrNoRunDefault: the project has no run defaults.
var ErrNoRunDefault = errx.NotFound("no run defaults for this project")

// DefaultStorage keeps projects' run defaults in "run_defaults" (HERO-196).
type DefaultStorage struct {
	coll *mongo.Collection
}

// NewDefaultStorage creates the storage.
func NewDefaultStorage(session *mg.Session) *DefaultStorage {
	return &DefaultStorage{coll: session.Collection("run_defaults")}
}

// Put sets the session tenant's defaults of a project (upsert).
func (s *DefaultStorage) Put(ctx context.Context, d *model.RunDefault) error {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "projectID", Value: d.ProjectID}})
	if _, err := s.coll.ReplaceOne(ctx, filter, d, options.Replace().SetUpsert(true)); err != nil {
		return fmt.Errorf("put run defaults: %w", err)
	}
	return nil
}

// Delete clears a project's defaults.
func (s *DefaultStorage) Delete(ctx context.Context, projectID bson.ObjectID) error {
	if _, err := s.coll.DeleteOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "projectID", Value: projectID}})); err != nil {
		return fmt.Errorf("delete run defaults: %w", err)
	}
	return nil
}

// DeleteByKey clears the defaults row saved under a project key. It works
// without the project: a deleted or renamed project leaves its row behind,
// and the row must stay removable (HERO-214).
func (s *DefaultStorage) DeleteByKey(ctx context.Context, projectKey string) error {
	if _, err := s.coll.DeleteMany(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "projectKey", Value: projectKey}})); err != nil {
		return fmt.Errorf("delete run defaults by key: %w", err)
	}
	return nil
}

// List returns the session tenant's defaults by project key.
func (s *DefaultStorage) List(ctx context.Context) ([]*model.RunDefault, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{}), options.Find().SetSort(bson.D{{Key: "projectKey", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("list run defaults: %w", err)
	}
	out := []*model.RunDefault{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode run defaults: %w", err)
	}
	return out, nil
}

// ForProject returns the session tenant's defaults of a project.
func (s *DefaultStorage) ForProject(ctx context.Context, projectID bson.ObjectID) (*model.RunDefault, error) {
	if tenant.Get(ctx) == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	var d model.RunDefault
	err := s.coll.FindOne(ctx, mg.WithTenant(ctx, bson.D{{Key: "projectID", Value: projectID}})).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNoRunDefault
	}
	if err != nil {
		return nil, fmt.Errorf("get run defaults: %w", err)
	}
	return &d, nil
}

// EnsureIndexes: one row per tenant and project.
func (s *DefaultStorage) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1}}, Options: options.Index().SetUnique(true)},
	})
	if err != nil {
		return fmt.Errorf("run defaults indexes: %w", err)
	}
	return nil
}
