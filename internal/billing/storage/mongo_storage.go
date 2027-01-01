// Package storage provides MongoDB-backed billing persistence.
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

	"iamhero.dev/internal/billing"
	"iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

const collectionName = "subscriptions"

var _ billing.Storage = (*MongoStorage)(nil)

// MongoStorage implements billing.Storage using MongoDB.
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

// EnsureIndexes creates the required indexes on the subscriptions collection.
func (s *MongoStorage) EnsureIndexes(ctx context.Context) error {
	indexes := []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "tenantID", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
	}

	_, err := mg.EnsureIndexes(ctx, s.coll, indexes)
	if err != nil {
		return fmt.Errorf("ensure subscription indexes: %w", err)
	}
	return nil
}

// FindByTenant returns the subscription for the current tenant.
func (s *MongoStorage) FindByTenant(ctx context.Context) (*model.Subscription, error) {
	filter := mg.MustWithTenant(ctx, bson.D{})

	var sub model.Subscription
	err := s.coll.FindOne(ctx, filter).Decode(&sub)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, billing.ErrSubscriptionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find subscription by tenant: %w", err)
	}
	return &sub, nil
}

// Create inserts a new subscription.
func (s *MongoStorage) Create(ctx context.Context, sub *model.Subscription) error {
	now := s.timeFn()
	sub.CreatedAt = now
	sub.UpdatedAt = now

	result, err := s.coll.InsertOne(ctx, sub)
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return billing.ErrSubscriptionExists.Wrap(err)
		}
		return fmt.Errorf("create subscription: %w", err)
	}

	if oid, ok := result.InsertedID.(bson.ObjectID); ok {
		sub.ID = oid
	}
	return nil
}

// Update updates an existing subscription.
func (s *MongoStorage) Update(ctx context.Context, sub *model.Subscription) error {
	sub.UpdatedAt = s.timeFn()

	filter := mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: sub.ID}})
	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "tier", Value: sub.Tier},
			{Key: "previousTier", Value: sub.PreviousTier},
			{Key: "plan", Value: sub.Plan},
			{Key: "changedAt", Value: sub.ChangedAt},
			{Key: "updatedAt", Value: sub.UpdatedAt},
		}},
	}

	result, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("update subscription: %w", err)
	}
	if result.MatchedCount == 0 {
		return billing.ErrSubscriptionNotFound
	}
	return nil
}
