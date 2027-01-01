// Package gtd — perspectives.go stores custom perspectives: named, saved
// filters ("Errands": available + tag errands) shown in the sidebar.
package gtd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// maxPerspectives bounds the sidebar.
const maxPerspectives = 30

// ErrPerspectiveNotFound is returned for unknown or foreign perspectives.
var ErrPerspectiveNotFound = errx.NotFound("perspective not found")

// Perspective is a saved filter.
type Perspective struct {
	ID        bson.ObjectID `bson:"_id,omitempty" json:"id"`
	TenantID  string        `bson:"tenantID"      json:"-"`
	Name      string        `bson:"name"          json:"name"`
	Filter    Filter        `bson:"filter"        json:"filter"`
	CreatedAt time.Time     `bson:"createdAt"     json:"createdAt"`
}

// Storage persists perspectives.
type Storage interface {
	Create(ctx context.Context, p *Perspective) error
	List(ctx context.Context) ([]*Perspective, error)
	FindByID(ctx context.Context, id bson.ObjectID) (*Perspective, error)
	Delete(ctx context.Context, id bson.ObjectID) error
	EnsureIndexes(ctx context.Context) error
}

// MongoStorage implements Storage on the "perspectives" collection.
type MongoStorage struct{ coll *mongo.Collection }

// NewMongoStorage creates the storage.
func NewMongoStorage(session *mg.Session) *MongoStorage {
	return &MongoStorage{coll: session.Collection("perspectives")}
}

// Create inserts a perspective.
func (s *MongoStorage) Create(ctx context.Context, p *Perspective) error {
	res, err := s.coll.InsertOne(ctx, p)
	if err != nil {
		return fmt.Errorf("insert perspective: %w", err)
	}
	if oid, ok := res.InsertedID.(bson.ObjectID); ok {
		p.ID = oid
	}
	return nil
}

// List returns the tenant's perspectives in creation order.
func (s *MongoStorage) List(ctx context.Context) ([]*Perspective, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{}), options.Find().SetSort(bson.D{{Key: "createdAt", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find perspectives: %w", err)
	}
	out := make([]*Perspective, 0)
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode perspectives: %w", err)
	}
	return out, nil
}

// FindByID returns one perspective of the tenant.
func (s *MongoStorage) FindByID(ctx context.Context, id bson.ObjectID) (*Perspective, error) {
	var p Perspective
	err := s.coll.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}})).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrPerspectiveNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find perspective: %w", err)
	}
	return &p, nil
}

// Delete removes a perspective of the tenant.
func (s *MongoStorage) Delete(ctx context.Context, id bson.ObjectID) error {
	res, err := s.coll.DeleteOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}}))
	if err != nil {
		return fmt.Errorf("delete perspective: %w", err)
	}
	if res.DeletedCount == 0 {
		return ErrPerspectiveNotFound
	}
	return nil
}

// EnsureIndexes creates the listing index.
func (s *MongoStorage) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "createdAt", Value: 1}}}}); err != nil {
		return fmt.Errorf("ensure perspective indexes: %w", err)
	}
	return nil
}

// SavePerspective validates and stores a new perspective.
func (s *Service) SavePerspective(ctx context.Context, name string, f Filter) (*Perspective, error) {
	if err := denyScoped(ctx); err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 60 {
		return nil, errx.Validation("perspective name must be 1-60 characters")
	}
	if !IsValidView(f.View) {
		return nil, errx.Validation("unknown view: " + f.View)
	}
	existing, err := s.perspectives.List(ctx)
	if err != nil {
		return nil, err
	}
	if len(existing) >= maxPerspectives {
		return nil, errx.Validation(fmt.Sprintf("at most %d perspectives", maxPerspectives))
	}
	p := &Perspective{TenantID: tenant.MustGet(ctx), Name: name, Filter: f, CreatedAt: utc.Now()}
	if err := s.perspectives.Create(ctx, p); err != nil {
		return nil, err
	}
	return p, nil
}

// Perspectives lists the user's perspectives.
func (s *Service) Perspectives(ctx context.Context) ([]*Perspective, error) {
	return s.perspectives.List(ctx)
}

// Perspective loads one perspective.
func (s *Service) Perspective(ctx context.Context, id string) (*Perspective, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, ErrPerspectiveNotFound
	}
	return s.perspectives.FindByID(ctx, oid)
}

// DeletePerspective removes one perspective.
func (s *Service) DeletePerspective(ctx context.Context, id string) error {
	if err := denyScoped(ctx); err != nil {
		return err
	}
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return ErrPerspectiveNotFound
	}
	return s.perspectives.Delete(ctx, oid)
}
