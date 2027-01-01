// Package webhook — storage.go persists subscriptions ("webhook_subscriptions")
// and inbound hooks ("inbound_hooks"); the bodies being delivered are in
// delivery_body.go ("webhook_bodies").
package webhook

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// ErrNotFound is returned for unknown or foreign subscriptions and hooks.
var ErrNotFound = errx.NotFound("webhook not found")

// Storage persists webhooks.
type Storage struct {
	subs   *mongo.Collection
	hooks  *mongo.Collection
	bodies *mongo.Collection
}

// NewStorage creates the storage.
func NewStorage(session *mg.Session) *Storage {
	return &Storage{subs: session.Collection("webhook_subscriptions"), hooks: session.Collection("inbound_hooks"), bodies: session.Collection("webhook_bodies")}
}

// CreateSubscription inserts a subscription.
func (s *Storage) CreateSubscription(ctx context.Context, sub *Subscription) error {
	res, err := s.subs.InsertOne(ctx, sub)
	if err != nil {
		return fmt.Errorf("insert subscription: %w", err)
	}
	if oid, ok := res.InsertedID.(bson.ObjectID); ok {
		sub.ID = oid
	}
	return nil
}

// ListSubscriptions returns the context tenant's subscriptions.
func (s *Storage) ListSubscriptions(ctx context.Context) ([]*Subscription, error) {
	return findAll[Subscription](ctx, s.subs, mg.MustWithTenant(ctx, bson.D{}))
}

// FindSubscription returns one subscription of the context tenant.
func (s *Storage) FindSubscription(ctx context.Context, id bson.ObjectID) (*Subscription, error) {
	var sub Subscription
	err := s.subs.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}})).Decode(&sub)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find subscription: %w", err)
	}
	return &sub, nil
}

// EnabledFor returns tenantID's enabled subscriptions for event type t.
// The tenant comes from the event, not a request context.
func (s *Storage) EnabledFor(ctx context.Context, tenantID, t string) ([]*Subscription, error) {
	return findAll[Subscription](ctx, s.subs, bson.D{{Key: "tenantID", Value: tenantID}, {Key: "enabled", Value: true}, {Key: "events", Value: t}})
}

// DeleteSubscription removes a subscription of the context tenant.
func (s *Storage) DeleteSubscription(ctx context.Context, id bson.ObjectID) error {
	res, err := s.subs.DeleteOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}}))
	if err != nil {
		return fmt.Errorf("delete subscription: %w", err)
	}
	if res.DeletedCount == 0 {
		return ErrNotFound
	}
	return nil
}

// SaveDeliveryOutcome updates the subscription after its delivery workflow.
func (s *Storage) SaveDeliveryOutcome(ctx context.Context, id bson.ObjectID, deliveryID, status string, failed bool) error {
	at := utc.Now()
	if len(status) > 300 {
		status = status[:300]
	}
	set := make(bson.D, 0, 3)
	set = append(set, bson.E{Key: "lastDeliveryAt", Value: at}, bson.E{Key: "lastStatus", Value: status}, bson.E{Key: "lastDeliveryID", Value: deliveryID})
	update := bson.D{{Key: "$set", Value: append(set, bson.E{Key: "failCount", Value: 0})}}
	if failed {
		update = bson.D{{Key: "$set", Value: set}, {Key: "$inc", Value: bson.D{{Key: "failCount", Value: 1}}}}
	}
	if _, err := s.subs.UpdateOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}, {Key: "lastDeliveryID", Value: bson.D{{Key: "$ne", Value: deliveryID}}}}), update); err != nil {
		return fmt.Errorf("record delivery: %w", err)
	}
	return nil
}

// StartTest remembers the running test, so a reloaded page can wait for it.
func (s *Storage) StartTest(ctx context.Context, id bson.ObjectID, key string) error {
	if _, err := s.subs.UpdateOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}}), bson.D{{Key: "$set", Value: bson.D{{Key: "testKey", Value: key}}}}); err != nil {
		return fmt.Errorf("remember webhook test: %w", err)
	}
	return nil
}

// EndTest forgets the test called key; a newer test stays.
func (s *Storage) EndTest(ctx context.Context, id bson.ObjectID, key string) error {
	if _, err := s.subs.UpdateOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}, {Key: "testKey", Value: key}}), bson.D{{Key: "$unset", Value: bson.D{{Key: "testKey", Value: ""}}}}); err != nil {
		return fmt.Errorf("forget webhook test: %w", err)
	}
	return nil
}

// CreateHook inserts an inbound hook.
func (s *Storage) CreateHook(ctx context.Context, h *InboundHook) error {
	res, err := s.hooks.InsertOne(ctx, h)
	if err != nil {
		return fmt.Errorf("insert inbound hook: %w", err)
	}
	if oid, ok := res.InsertedID.(bson.ObjectID); ok {
		h.ID = oid
	}
	return nil
}

// ListHooks returns the context tenant's inbound hooks.
func (s *Storage) ListHooks(ctx context.Context) ([]*InboundHook, error) {
	return findAll[InboundHook](ctx, s.hooks, mg.MustWithTenant(ctx, bson.D{}))
}

// CountIn counts the subscriptions and inbound hooks of these tenants together.
func (s *Storage) CountIn(ctx context.Context, tenantIDs []string) (int64, error) {
	filter := bson.D{{Key: "tenantID", Value: bson.D{{Key: "$in", Value: tenantIDs}}}}
	subs, err := s.subs.CountDocuments(ctx, filter)
	if err != nil {
		return 0, fmt.Errorf("count subscriptions: %w", err)
	}
	hooks, err := s.hooks.CountDocuments(ctx, filter)
	if err != nil {
		return 0, fmt.Errorf("count inbound hooks: %w", err)
	}
	return subs + hooks, nil
}

// HookByTokenHash finds an inbound hook across tenants by its token hash.
func (s *Storage) HookByTokenHash(ctx context.Context, hash string) (*InboundHook, error) {
	var h InboundHook
	err := s.hooks.FindOne(ctx, bson.D{{Key: "tokenHash", Value: hash}}).Decode(&h)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find inbound hook: %w", err)
	}
	return &h, nil
}

// TouchHook records use of an inbound hook.
func (s *Storage) TouchHook(ctx context.Context, id bson.ObjectID, at time.Time) error {
	if _, err := s.hooks.UpdateOne(ctx, bson.D{{Key: "_id", Value: id}}, bson.D{{Key: "$set", Value: bson.D{{Key: "lastUsedAt", Value: at}}}}); err != nil {
		return fmt.Errorf("touch inbound hook: %w", err)
	}
	return nil
}

// DeleteHook removes an inbound hook of the context tenant.
func (s *Storage) DeleteHook(ctx context.Context, id bson.ObjectID) error {
	res, err := s.hooks.DeleteOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}}))
	if err != nil {
		return fmt.Errorf("delete inbound hook: %w", err)
	}
	if res.DeletedCount == 0 {
		return ErrNotFound
	}
	return nil
}

// EnsureIndexes creates lookup indexes.
func (s *Storage) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.subs, []mongo.IndexModel{{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "enabled", Value: 1}, {Key: "events", Value: 1}}}}); err != nil {
		return fmt.Errorf("ensure subscription indexes: %w", err)
	}
	if _, err := mg.EnsureIndexes(ctx, s.hooks, []mongo.IndexModel{{Keys: bson.D{{Key: "tokenHash", Value: 1}}, Options: options.Index().SetUnique(true)}}); err != nil {
		return fmt.Errorf("ensure inbound hook indexes: %w", err)
	}
	return s.ensureBodyIndexes(ctx)
}

// findAll runs a find sorted by creation time.
func findAll[T any](ctx context.Context, coll *mongo.Collection, filter bson.D) ([]*T, error) {
	cur, err := coll.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "createdAt", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find webhooks: %w", err)
	}
	out := make([]*T, 0)
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode webhooks: %w", err)
	}
	return out, nil
}
