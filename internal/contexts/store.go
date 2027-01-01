package contexts

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
)

// Collection is the Mongo collection of contexts.
const Collection = "contexts"

// Store keeps contexts; every call is scoped to the caller's tenant.
type Store struct {
	coll *mongo.Collection
}

// NewStore wraps the collection.
func NewStore(coll *mongo.Collection) *Store { return &Store{coll: coll} }

// EnsureIndexes adds the unique name per tenant and user.
func (s *Store) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{{
		Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "userID", Value: 1}, {Key: "name", Value: 1}},
		Options: options.Index().SetUnique(true),
	}})
	if err != nil {
		return fmt.Errorf("contexts indexes: %w", err)
	}
	return nil
}

// List returns every context of the tenant.
func (s *Store) List(ctx context.Context) ([]Context, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{}), options.Find().SetSort(bson.D{{Key: "name", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find contexts: %w", err)
	}
	var out []Context
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode contexts: %w", err)
	}
	return out, nil
}

// Find returns the context with this name, or errx.NotFound.
func (s *Store) Find(ctx context.Context, name string) (*Context, error) {
	var c Context
	err := s.coll.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "name", Value: name}})).Decode(&c)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errx.NotFound("no context " + name)
	}
	if err != nil {
		return nil, fmt.Errorf("find context: %w", err)
	}
	return &c, nil
}

// Insert stores a new context; a name taken meanwhile is a conflict.
func (s *Store) Insert(ctx context.Context, c *Context) error {
	_, err := s.coll.InsertOne(ctx, c)
	if mongo.IsDuplicateKeyError(err) {
		return errx.Conflict("context " + c.Name + " already exists")
	}
	if err != nil {
		return fmt.Errorf("insert context: %w", err)
	}
	return nil
}

// Describe fills the description (and vector) of an existing context that
// had none.
func (s *Store) Describe(ctx context.Context, c *Context) error {
	_, err := s.coll.UpdateOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: c.ID}}), bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "description", Value: c.Description}, {Key: "model", Value: c.Model},
			{Key: "vector", Value: c.Vector}, {Key: "unchecked", Value: c.Unchecked},
		}},
		{Key: "$unset", Value: bson.D{{Key: "needsDescription", Value: ""}}},
	})
	if err != nil {
		return fmt.Errorf("describe context: %w", err)
	}
	return nil
}
