// Package storage keeps run secrets in the "run_secrets" collection.
package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runsecret/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
)

// ErrNotFound: the project has no secret with that name.
var ErrNotFound = errx.NotFound("no such run secret")

// Storage keeps one document per (tenant, project, name).
type Storage struct {
	coll *mongo.Collection
}

// New creates the storage.
func New(session *mg.Session) *Storage {
	return &Storage{coll: session.Collection("run_secrets")}
}

// Put sets a secret of the session tenant's project (upsert): the sealed
// list is replaced whole, so a re-entered value drops every older blob.
func (s *Storage) Put(ctx context.Context, sec *model.Secret) error {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "projectID", Value: sec.ProjectID}, {Key: "name", Value: sec.Name}})
	set := bson.D{{Key: "sealed", Value: sec.Sealed}, {Key: "updatedAt", Value: sec.UpdatedAt}}
	if _, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: set}}, options.UpdateOne().SetUpsert(true)); err != nil {
		return fmt.Errorf("put run secret: %w", err)
	}
	return nil
}

// Delete removes a secret of the session tenant's project.
func (s *Storage) Delete(ctx context.Context, projectID bson.ObjectID, name string) error {
	res, err := s.coll.DeleteOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "projectID", Value: projectID}, {Key: "name", Value: name}}))
	if err != nil {
		return fmt.Errorf("delete run secret: %w", err)
	}
	if res.DeletedCount == 0 {
		return ErrNotFound
	}
	return nil
}

// List returns a project's secrets of the session tenant, by name.
func (s *Storage) List(ctx context.Context, projectID bson.ObjectID) ([]*model.Secret, error) {
	return s.find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "projectID", Value: projectID}}))
}

// ListFor is List with an explicit tenant: a lease has the runner's tenant,
// not a session.
func (s *Storage) ListFor(ctx context.Context, tenantID string, projectID bson.ObjectID) ([]*model.Secret, error) {
	return s.find(ctx, bson.D{{Key: "tenantID", Value: tenantID}, {Key: "projectID", Value: projectID}})
}

func (s *Storage) find(ctx context.Context, filter bson.D) ([]*model.Secret, error) {
	cur, err := s.coll.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "name", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("list run secrets: %w", err)
	}
	out := []*model.Secret{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode run secrets: %w", err)
	}
	return out, nil
}

// Get returns one secret of the session tenant's project.
func (s *Storage) Get(ctx context.Context, projectID bson.ObjectID, name string) (*model.Secret, error) {
	var sec model.Secret
	err := s.coll.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "projectID", Value: projectID}, {Key: "name", Value: name}})).Decode(&sec)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get run secret: %w", err)
	}
	return &sec, nil
}

// EnsureIndexes: one secret per tenant, project and name.
func (s *Storage) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1}, {Key: "name", Value: 1}}, Options: options.Index().SetUnique(true)},
	})
	if err != nil {
		return fmt.Errorf("ensure run secret indexes: %w", err)
	}
	return nil
}
