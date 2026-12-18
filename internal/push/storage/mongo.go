// Package storage persists push subscriptions in "push_subscriptions".
package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/push"
	"iamhero.dev/internal/push/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

var _ push.Storage = (*MongoStorage)(nil)

// MongoStorage implements push.Storage.
type MongoStorage struct {
	coll *mongo.Collection
}

// NewMongoStorage creates the storage.
func NewMongoStorage(session *mg.Session) *MongoStorage {
	return &MongoStorage{coll: session.Collection("push_subscriptions")}
}

// tenantFilter scopes a filter to the context tenant. Unlike
// mg.MustWithTenant it returns an error instead of panicking: ListByTenant and
// Forget run in the waiter's activity, where a panic would crash the worker
// and a missing scope would read other tenants' devices.
func tenantFilter(ctx context.Context, f bson.D) (bson.D, error) {
	tid := tenant.Get(ctx)
	if tid == "" {
		return nil, errors.New("push storage: tenant missing from context")
	}
	return append(bson.D{{Key: "tenantID", Value: tid}}, f...), nil
}

// Upsert stores s by (tenant, endpoint) and fills s.ID. The endpoint index is
// unique across tenants (a browser profile has one subscription per site), so
// an endpoint another tenant already holds cannot be inserted: the unique
// index rejects it and the caller gets push.ErrEndpointTaken instead of
// taking the device over (HERO-264). The other account has to remove the
// device first (sign-out / settings list).
func (s *MongoStorage) Upsert(ctx context.Context, sub *model.Subscription) error {
	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "tenantID", Value: sub.TenantID}, {Key: "userID", Value: sub.UserID},
			{Key: "p256dh", Value: sub.P256dh}, {Key: "auth", Value: sub.Auth}, {Key: "userAgent", Value: sub.UserAgent},
		}},
		{Key: "$setOnInsert", Value: bson.D{{Key: "createdAt", Value: sub.CreatedAt}}},
	}
	opts := options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)
	filter := bson.D{{Key: "tenantID", Value: sub.TenantID}, {Key: "endpoint", Value: sub.Endpoint}}
	var out model.Subscription
	err := s.coll.FindOneAndUpdate(ctx, filter, update, opts).Decode(&out)
	if mongo.IsDuplicateKeyError(err) { // two requests upserting the same new endpoint: the second one updates
		err = s.coll.FindOneAndUpdate(ctx, filter, update, opts).Decode(&out)
		if mongo.IsDuplicateKeyError(err) { // still a duplicate: the endpoint belongs to another tenant
			return push.ErrEndpointTaken
		}
	}
	if err != nil {
		return fmt.Errorf("upsert push subscription: %w", err)
	}
	sub.ID, sub.CreatedAt = out.ID, out.CreatedAt
	return nil
}

// ListByUser lists the user's devices of the session tenant, oldest first.
func (s *MongoStorage) ListByUser(ctx context.Context, userID string) ([]*model.Subscription, error) {
	return s.find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "userID", Value: userID}}))
}

// ListForUser lists the user's devices in every tenant (see push.Storage).
func (s *MongoStorage) ListForUser(ctx context.Context, userID string) ([]*model.Subscription, error) {
	return s.find(ctx, bson.D{{Key: "userID", Value: userID}})
}

// ListByTenant lists every device of the context tenant (the waiter's path).
func (s *MongoStorage) ListByTenant(ctx context.Context) ([]*model.Subscription, error) {
	filter, err := tenantFilter(ctx, bson.D{})
	if err != nil {
		return nil, err
	}
	return s.find(ctx, filter)
}

func (s *MongoStorage) find(ctx context.Context, filter bson.D) ([]*model.Subscription, error) {
	cur, err := s.coll.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "createdAt", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find push subscriptions: %w", err)
	}
	out := []*model.Subscription{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode push subscriptions: %w", err)
	}
	return out, nil
}

// DeleteByEndpoint removes the user's device with this endpoint. Removing a
// device that is already gone is not an error (the browser's own state is the
// source of truth).
func (s *MongoStorage) DeleteByEndpoint(ctx context.Context, userID, endpoint string) error {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "userID", Value: userID}, {Key: "endpoint", Value: endpoint}})
	if _, err := s.coll.DeleteOne(ctx, filter); err != nil {
		return fmt.Errorf("delete push subscription: %w", err)
	}
	return nil
}

// DeleteByID removes one of the user's devices (the settings list).
func (s *MongoStorage) DeleteByID(ctx context.Context, userID string, id bson.ObjectID) error {
	res, err := s.coll.DeleteOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "userID", Value: userID}, {Key: "_id", Value: id}}))
	if err != nil {
		return fmt.Errorf("delete push subscription: %w", err)
	}
	if res.DeletedCount == 0 {
		return push.ErrNotFound
	}
	return nil
}

// Forget removes a device by id within the context tenant (activity path).
func (s *MongoStorage) Forget(ctx context.Context, id bson.ObjectID) error {
	filter, err := tenantFilter(ctx, bson.D{{Key: "_id", Value: id}})
	if err != nil {
		return err
	}
	if _, err := s.coll.DeleteOne(ctx, filter); err != nil {
		return fmt.Errorf("forget push subscription: %w", err)
	}
	return nil
}

// EnsureIndexes creates the unique endpoint index and the per-user listing index.
func (s *MongoStorage) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "endpoint", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "userID", Value: 1}, {Key: "createdAt", Value: 1}}},
	})
	if err != nil {
		return fmt.Errorf("ensure push indexes: %w", err)
	}
	return nil
}
