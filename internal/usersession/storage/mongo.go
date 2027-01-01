// Package storage persists session records in the "user_sessions" collection.
package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/usersession"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

var _ usersession.Storage = (*MongoStorage)(nil)

// MongoStorage implements usersession.Storage.
type MongoStorage struct {
	coll *mongo.Collection
}

// NewMongoStorage creates the storage.
func NewMongoStorage(session *mg.Session) *MongoStorage {
	return &MongoStorage{coll: session.Collection("user_sessions")}
}

// EnsureIndexes creates the tenant listing index and the TTL index that
// removes a record once its session has expired (expireAfterSeconds 0 =
// "at expiresAt").
func (s *MongoStorage) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "createdAt", Value: -1}}},
		{Keys: bson.D{{Key: "expiresAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
	})
	return err
}

// Create inserts a record.
func (s *MongoStorage) Create(ctx context.Context, rec *usersession.Session) error {
	if _, err := s.coll.InsertOne(ctx, rec); err != nil {
		return fmt.Errorf("insert user session: %w", err)
	}
	return nil
}

// FindByID loads a record by its handle. Not tenant-filtered: the guard runs
// before any service call and compares the owner itself.
func (s *MongoStorage) FindByID(ctx context.Context, id string) (*usersession.Session, error) {
	var rec usersession.Session
	err := s.coll.FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Decode(&rec)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, usersession.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find user session: %w", err)
	}
	return &rec, nil
}

// ListByTenant lists the live sessions of the person behind the request. A
// browser session belongs to the person who signed in (its record carries
// their own id as the tenant), never to the shared tenant they may be working
// in: a member must not list or sign out another member's browsers. With no
// person in ctx the tenant is the person, as before shared tenants.
// (Delete follows the same rule.), newest first.
func (s *MongoStorage) ListByTenant(ctx context.Context, now time.Time) ([]*usersession.Session, error) {
	filter := bson.D{{Key: "tenantID", Value: actor.OwnerOr(ctx, tenant.MustGet(ctx))}, {Key: "expiresAt", Value: bson.D{{Key: "$gt", Value: now}}}}
	cur, err := s.coll.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}))
	if err != nil {
		return nil, fmt.Errorf("list user sessions: %w", err)
	}
	out := []*usersession.Session{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode user sessions: %w", err)
	}
	return out, nil
}

// Delete removes one record of the tenant in ctx.
func (s *MongoStorage) Delete(ctx context.Context, id string) error {
	res, err := s.coll.DeleteOne(ctx, bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: actor.OwnerOr(ctx, tenant.MustGet(ctx))}})
	if err != nil {
		return fmt.Errorf("delete user session: %w", err)
	}
	if res.DeletedCount == 0 {
		return usersession.ErrNotFound
	}
	return nil
}

// Touch sets lastSeenAt. The id is the proof (unguessable), so no tenant filter.
func (s *MongoStorage) Touch(ctx context.Context, id string, at time.Time) error {
	_, err := s.coll.UpdateOne(ctx, bson.D{{Key: "_id", Value: id}}, bson.D{{Key: "$set", Value: bson.D{{Key: "lastSeenAt", Value: at}}}})
	if err != nil {
		return fmt.Errorf("touch user session: %w", err)
	}
	return nil
}
