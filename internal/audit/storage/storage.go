// Package storage provides MongoDB-backed audit log persistence.
package storage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	"iamhero.dev/internal/audit"
	"iamhero.dev/internal/audit/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const (
	collectionName = "audit_logs"
	maxPerPage     = 100
)

// MongoStorage implements audit.Storage using MongoDB.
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

// compile-time check
var _ audit.Storage = (*MongoStorage)(nil)

// EnsureIndexes creates the required indexes on the audit collection.
func (s *MongoStorage) EnsureIndexes(ctx context.Context) error {
	indexes := []mongo.IndexModel{
		{Keys: bson.D{{Key: "objectResource", Value: 1}}},
		{Keys: bson.D{{Key: "objectAction", Value: 1}}},
		{Keys: bson.D{{Key: "userID", Value: 1}}},
		{Keys: bson.D{{Key: "objectID", Value: 1}}},
		{Keys: bson.D{{Key: "createdAt", Value: -1}}},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "createdAt", Value: -1}}},
		{Keys: bson.D{
			{Key: "objectResource", Value: 1},
			{Key: "createdAt", Value: -1},
		}},
	}

	_, err := mg.EnsureIndexes(ctx, s.coll, indexes)
	if err != nil {
		return fmt.Errorf("ensure audit indexes: %w", err)
	}
	return nil
}

// tenantFilter scopes a read to the context tenant. A context without a
// tenant is an error, never an unscoped read of every account's log
// (HERO-264).
func tenantFilter(ctx context.Context, f bson.D) (bson.D, error) {
	tid := tenant.Get(ctx)
	if tid == "" {
		return nil, errx.Unauthorized("audit log: tenant missing from context")
	}
	return append(bson.D{{Key: "tenantID", Value: tid}}, f...), nil
}

// Insert stores an audit entry asynchronously (fire-and-forget).
//
// The write outlives the request, and Fiber hands out strings (headers, form
// values, path parameters) that point into a buffer the next request
// overwrites. So the whole entry is encoded here, which copies every value in
// it, From and To included, and the goroutine gets nothing of the caller's.
func (s *MongoStorage) Insert(ctx context.Context, a *model.Audit) {
	log := logctx.L(ctx, s.log).With(
		zap.String("resource", strings.Clone(a.ObjectResource)),
		zap.String("action", strings.Clone(string(a.ObjectAction))),
		zap.String("objectID", strings.Clone(a.ObjectID)),
	)
	doc, err := bson.Marshal(&model.AuditEntry{
		TenantID:       tenant.Get(ctx),
		From:           a.From,
		To:             a.To,
		ObjectResource: a.ObjectResource,
		ObjectAction:   a.ObjectAction,
		UserID:         a.UserID,
		ObjectID:       a.ObjectID,
		CreatedAt:      s.timeFn(),
	})
	if err != nil {
		log.Error("failed to encode audit entry", zap.Error(err))
		return
	}

	// Not derived from ctx either: the driver asks a context for its values, and
	// the request's one is reused too. It carries the trace id only.
	detached := logctx.Detach(ctx)
	go func() { //nolint:gosec // G118: deriving from ctx races with fasthttp's request reuse
		insertCtx, cancel := context.WithTimeout(detached, 5*time.Second)
		defer cancel()

		if _, err := s.coll.InsertOne(insertCtx, bson.Raw(doc)); err != nil {
			log.Error("failed to insert audit entry", zap.Error(err))
		}
	}()
}

// List returns audit entries matching the filter.
func (s *MongoStorage) List(ctx context.Context, f *model.Filter) ([]*model.AuditEntry, int64, error) {
	filter, err := tenantFilter(ctx, bson.D{})
	if err != nil {
		return nil, 0, err
	}

	if f.ObjectResource != "" {
		filter = append(filter, bson.E{Key: "objectResource", Value: f.ObjectResource})
	}
	if f.ObjectAction != "" {
		filter = append(filter, bson.E{Key: "objectAction", Value: f.ObjectAction})
	}
	if f.UserID != "" {
		filter = append(filter, bson.E{Key: "userID", Value: f.UserID})
	}
	if f.ObjectID != "" {
		filter = append(filter, bson.E{Key: "objectID", Value: f.ObjectID})
	}

	if f.FromDate != nil || f.ToDate != nil {
		dateFilter := bson.D{}
		if f.FromDate != nil {
			dateFilter = append(dateFilter, bson.E{Key: "$gte", Value: *f.FromDate})
		}
		if f.ToDate != nil {
			dateFilter = append(dateFilter, bson.E{Key: "$lte", Value: *f.ToDate})
		}
		filter = append(filter, bson.E{Key: "createdAt", Value: dateFilter})
	}

	total, err := s.coll.CountDocuments(ctx, filter)
	if err != nil {
		return nil, 0, fmt.Errorf("count audit entries: %w", err)
	}

	perPage := f.GetPerPage()
	if perPage > maxPerPage {
		perPage = maxPerPage
	}
	skip := (f.GetPage() - 1) * perPage

	opts := options.Find().
		SetSort(bson.D{{Key: "createdAt", Value: -1}}).
		SetSkip(skip).
		SetLimit(perPage)

	cursor, err := s.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, 0, fmt.Errorf("find audit entries: %w", err)
	}
	defer cursor.Close(ctx)

	var results []*model.AuditEntry
	if err := cursor.All(ctx, &results); err != nil {
		return nil, 0, fmt.Errorf("decode audit entries: %w", err)
	}

	return results, total, nil
}

// FindByID returns a single audit entry by ID.
func (s *MongoStorage) FindByID(ctx context.Context, id string) (*model.AuditEntry, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, errx.Validation("invalid audit entry ID")
	}

	filter, err := tenantFilter(ctx, bson.D{{Key: "_id", Value: oid}})
	if err != nil {
		return nil, err
	}
	var entry model.AuditEntry
	err = s.coll.FindOne(ctx, filter).Decode(&entry)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errx.NotFound("audit entry not found")
	}
	if err != nil {
		return nil, fmt.Errorf("find audit entry: %w", err)
	}

	return &entry, nil
}

// GetResourceTypes returns distinct resource types in the audit log.
func (s *MongoStorage) GetResourceTypes(ctx context.Context) ([]string, error) {
	filter, err := tenantFilter(ctx, bson.D{})
	if err != nil {
		return nil, err
	}
	var types []string
	if err := s.coll.Distinct(ctx, "objectResource", filter).Decode(&types); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, nil
		}
		return nil, fmt.Errorf("get resource types: %w", err)
	}

	return types, nil
}
