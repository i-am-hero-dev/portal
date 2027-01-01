// Package storage provides MongoDB-backed project persistence.
package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const collectionName = "projects"

var _ project.Storage = (*MongoStorage)(nil)

// MongoStorage implements project.Storage using MongoDB.
type MongoStorage struct {
	coll   *mongo.Collection
	log    *zap.Logger
	timeFn func() time.Time
}

// NewMongoStorage creates a new MongoStorage.
func NewMongoStorage(session *mg.Session, log *zap.Logger) *MongoStorage {
	return &MongoStorage{
		coll:   session.Collection(collectionName),
		log:    log,
		timeFn: utc.DefaultTimeFn(),
	}
}

// SetTimeFn sets the time function for testing.
func (s *MongoStorage) SetTimeFn(timeFn func() time.Time) {
	s.timeFn = timeFn
}

// EnsureIndexes creates the required indexes on the projects collection.
func (s *MongoStorage) EnsureIndexes(ctx context.Context) error {
	indexes := []mongo.IndexModel{
		{
			Keys: bson.D{{Key: "tenantID", Value: 1}},
		},
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "name", Value: 1},
			},
			Options: options.Index().
				SetUnique(true).
				SetPartialFilterExpression(bson.D{{Key: "deletedAt", Value: nil}}),
		},
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "key", Value: 1},
			},
			Options: options.Index().
				SetUnique(true).
				SetPartialFilterExpression(bson.D{{Key: "deletedAt", Value: nil}}),
		},
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "deletedAt", Value: 1},
			},
		},
	}

	_, err := mg.EnsureIndexes(ctx, s.coll, indexes)
	if err != nil {
		return fmt.Errorf("ensure project indexes: %w", err)
	}
	return nil
}

// Create inserts a new project.
func (s *MongoStorage) Create(ctx context.Context, p *model.Project) error {
	now := s.timeFn()
	p.CreatedAt = now
	p.UpdatedAt = now

	result, err := s.coll.InsertOne(ctx, p)
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return errx.Conflict("project with this name already exists")
		}
		return fmt.Errorf("create project: %w", err)
	}

	if oid, ok := result.InsertedID.(bson.ObjectID); ok {
		p.ID = oid
	}
	return nil
}

// FindByID finds a project by ID with tenant isolation.
func (s *MongoStorage) FindByID(ctx context.Context, id bson.ObjectID) (*model.Project, error) {
	return s.findOne(ctx, id, options.FindOne())
}

// brief are the fields of a project without its texts, which can be long: a page
// that lists sessions shows none of them.
var brief = bson.D{{Key: "key", Value: 1}, {Key: "name", Value: 1}, {Key: "area", Value: 1}, {Key: "settings", Value: 1}, {Key: "deletedAt", Value: 1}}

// BriefByID is FindByID with only the brief fields.
func (s *MongoStorage) BriefByID(ctx context.Context, id bson.ObjectID) (*model.Project, error) {
	return s.findOne(ctx, id, options.FindOne().SetProjection(brief))
}

func (s *MongoStorage) findOne(ctx context.Context, id bson.ObjectID, opts *options.FindOneOptionsBuilder) (*model.Project, error) {
	// The task service reads a task's project from Temporal activities, which
	// have no HTTP session: without a tenant refuse with an error, neither
	// panic nor match another tenant's project.
	if tenant.Get(ctx) == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	filter := areascope.ProjectFilter(ctx, mg.WithTenant(ctx, bson.D{{Key: "_id", Value: id}}))

	var p model.Project
	err := s.coll.FindOne(ctx, filter, opts).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, project.ErrProjectNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find project by id: %w", err)
	}
	return &p, nil
}

// FindByTenant returns all active projects for the current tenant.
func (s *MongoStorage) FindByTenant(ctx context.Context) ([]*model.Project, error) {
	return s.findOfTenant(ctx, options.Find())
}

// BriefByTenant is FindByTenant with only the brief fields.
func (s *MongoStorage) BriefByTenant(ctx context.Context) ([]*model.Project, error) {
	return s.findOfTenant(ctx, options.Find().SetProjection(brief))
}

func (s *MongoStorage) findOfTenant(ctx context.Context, opts *options.FindOptionsBuilder) ([]*model.Project, error) {
	if tenant.Get(ctx) == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	filter := areascope.ProjectFilter(ctx, mg.WithTenant(ctx, bson.D{{Key: "deletedAt", Value: nil}}))

	cursor, err := s.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find projects by tenant: %w", err)
	}

	var projects []*model.Project
	if err := cursor.All(ctx, &projects); err != nil {
		return nil, fmt.Errorf("decode projects: %w", err)
	}
	return projects, nil
}

// CountByTenant returns the number of active (non-deleted) projects for the current tenant.
func (s *MongoStorage) CountByTenant(ctx context.Context) (int64, error) {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "deletedAt", Value: nil}})

	count, err := s.coll.CountDocuments(ctx, filter)
	if err != nil {
		return 0, fmt.Errorf("count projects by tenant: %w", err)
	}
	return count, nil
}

// SoftDelete sets the deletedAt field on a project.
// Only matches non-deleted projects to prevent overwriting an existing deletedAt timestamp.
func (s *MongoStorage) SoftDelete(ctx context.Context, id bson.ObjectID) error {
	filter := areascope.ProjectFilter(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}, {Key: "deletedAt", Value: nil}}))
	now := s.timeFn()
	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "deletedAt", Value: now},
			{Key: "updatedAt", Value: now},
		}},
	}

	result, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("soft delete project: %w", err)
	}
	if result.MatchedCount == 0 {
		return project.ErrProjectNotFound
	}
	return nil
}
