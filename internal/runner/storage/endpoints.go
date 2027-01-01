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
)

// ErrNoEndpoint: the project has no model endpoint.
var ErrNoEndpoint = errx.NotFound("no model endpoint for this project")

// EndpointStorage keeps model endpoints in "run_endpoints", one per project and
// person: the key goes to that person's runners only.
type EndpointStorage struct {
	coll *mongo.Collection
}

// NewEndpointStorage creates the storage.
func NewEndpointStorage(session *mg.Session) *EndpointStorage {
	return &EndpointStorage{coll: session.Collection("run_endpoints")}
}

// Put sets the caller's endpoint of the project (upsert).
func (s *EndpointStorage) Put(ctx context.Context, e *model.Endpoint) error {
	filter := mg.MustWithOwner(ctx, bson.D{{Key: "projectID", Value: e.ProjectID}})
	_, err := s.coll.ReplaceOne(ctx, filter, e, options.Replace().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("put endpoint: %w", err)
	}
	return nil
}

// Delete clears the caller's endpoint of a project.
func (s *EndpointStorage) Delete(ctx context.Context, projectID bson.ObjectID) error {
	if _, err := s.coll.DeleteOne(ctx, mg.MustWithOwner(ctx, bson.D{{Key: "projectID", Value: projectID}})); err != nil {
		return fmt.Errorf("delete endpoint: %w", err)
	}
	return nil
}

// List returns the caller's endpoints in the session tenant.
func (s *EndpointStorage) List(ctx context.Context) ([]*model.Endpoint, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithOwner(ctx, bson.D{}), options.Find().SetSort(bson.D{{Key: "projectKey", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("list endpoints: %w", err)
	}
	out := []*model.Endpoint{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode endpoints: %w", err)
	}
	return out, nil
}

// ForProject returns ownerID's endpoint of a project; tenant and owner are
// explicit (lease: those of the run).
func (s *EndpointStorage) ForProject(ctx context.Context, tenantID, ownerID string, projectID bson.ObjectID) (*model.Endpoint, error) {
	var e model.Endpoint
	err := s.coll.FindOne(ctx, bson.D{{Key: "tenantID", Value: tenantID}, {Key: "projectID", Value: projectID}, mg.OwnerMatch(tenantID, ownerID)}).Decode(&e)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNoEndpoint
	}
	if err != nil {
		return nil, fmt.Errorf("get endpoint: %w", err)
	}
	return &e, nil
}

// EnsureIndexes: one endpoint per tenant, project and owner. The index without
// the owner is dropped: it would refuse a second member's endpoint.
func (s *EndpointStorage) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1}, {Key: "ownerID", Value: 1}}, Options: options.Index().SetUnique(true)},
	})
	if err != nil {
		return fmt.Errorf("ensure endpoint indexes: %w", err)
	}
	return mg.DropIndex(ctx, s.coll, "tenantID_1_projectID_1")
}
