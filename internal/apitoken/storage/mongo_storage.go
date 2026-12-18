// Package storage persists api tokens in the "api_tokens" collection.
package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/mg"
)

// fieldRevokedAt is the token field set when the owner revokes it.
const fieldRevokedAt = "revokedAt"

var _ apitoken.Storage = (*MongoStorage)(nil)

// MongoStorage implements apitoken.Storage.
type MongoStorage struct {
	coll *mongo.Collection
}

// NewMongoStorage creates the storage.
func NewMongoStorage(session *mg.Session) *MongoStorage {
	return &MongoStorage{coll: session.Collection("api_tokens")}
}

// Create inserts a token.
func (s *MongoStorage) Create(ctx context.Context, t *model.Token) error {
	res, err := s.coll.InsertOne(ctx, t)
	if err != nil {
		return fmt.Errorf("insert api token: %w", err)
	}
	if oid, ok := res.InsertedID.(bson.ObjectID); ok {
		t.ID = oid
	}
	return nil
}

// FindByTenant lists the tenant's tokens, revoked ones included, newest first.
func (s *MongoStorage) FindByTenant(ctx context.Context) ([]*model.Token, error) {
	return s.find(ctx, bson.D{})
}

// FindActive lists the tenant's tokens that are not revoked, newest first.
// Revoked ones are not read from the database at all (HERO-245).
func (s *MongoStorage) FindActive(ctx context.Context) ([]*model.Token, error) {
	return s.find(ctx, bson.D{{Key: fieldRevokedAt, Value: nil}})
}

// FindRevoked lists the tenant's revoked tokens worth showing, newest first.
func (s *MongoStorage) FindRevoked(ctx context.Context) ([]*model.Token, error) {
	return s.find(ctx, revokedFilter())
}

// CountRevoked counts what FindRevoked would list, for the "revoked (N)" link.
func (s *MongoStorage) CountRevoked(ctx context.Context) (int, error) {
	n, err := s.coll.CountDocuments(ctx, mg.MustWithTenant(ctx, ownedBy(ctx, revokedFilter())))
	if err != nil {
		return 0, fmt.Errorf("count revoked api tokens: %w", err)
	}
	return int(n), nil
}

// revokedFilter matches revoked tokens a person created. Run tokens (one per
// agent run, deleted by TTL) and the per-turn "Assistant" tokens are noise,
// so they never count and are never listed, as before HERO-245.
func revokedFilter() bson.D {
	return bson.D{
		{Key: fieldRevokedAt, Value: bson.D{{Key: "$ne", Value: nil}}},
		{Key: "runID", Value: bson.D{{Key: "$exists", Value: false}}},
		{Key: "name", Value: bson.D{{Key: "$ne", Value: "Assistant"}}},
		// Computer tokens are listed on the Computers card of the Access page.
		{Key: "purpose", Value: bson.D{{Key: "$ne", Value: apitoken.PurposeComputer}}},
	}
}

// ownedBy narrows a filter to the keys of the person behind the request: in a
// shared tenant a member must not list, count or revoke another member's keys.
// Keys with no maker recorded (made before shared tenants) match too: their
// tenant is their person, and the tenant filter already limits them. With no
// person known (a worker) the filter is left as it is.
func ownedBy(ctx context.Context, f bson.D) bson.D {
	me := actor.Owner(ctx)
	if me == "" {
		return f
	}
	return append(f, bson.E{Key: "userID", Value: bson.D{{Key: "$in", Value: bson.A{me, nil}}}})
}

func (s *MongoStorage) find(ctx context.Context, extra bson.D) ([]*model.Token, error) {
	filter := mg.MustWithTenant(ctx, ownedBy(ctx, extra))
	cur, err := s.coll.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}))
	if err != nil {
		return nil, fmt.Errorf("find api tokens: %w", err)
	}
	out := []*model.Token{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode api tokens: %w", err)
	}
	return out, nil
}

// FindActiveByHash finds a non-revoked token by hash. Deliberately not
// tenant-filtered: the request has no tenant yet, the token determines it.
func (s *MongoStorage) FindActiveByHash(ctx context.Context, hash string) (*model.Token, error) {
	var t model.Token
	err := s.coll.FindOne(ctx, bson.D{{Key: "hash", Value: hash}, {Key: fieldRevokedAt, Value: nil}}).Decode(&t)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, apitoken.ErrTokenNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find api token by hash: %w", err)
	}
	return &t, nil
}

// Revoke marks a token of the current tenant revoked.
func (s *MongoStorage) Revoke(ctx context.Context, id bson.ObjectID, at time.Time) error {
	filter := mg.MustWithTenant(ctx, ownedBy(ctx, bson.D{{Key: "_id", Value: id}, {Key: fieldRevokedAt, Value: nil}}))
	res, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: fieldRevokedAt, Value: at}}}})
	if err != nil {
		return fmt.Errorf("revoke api token: %w", err)
	}
	if res.MatchedCount == 0 {
		return apitoken.ErrTokenNotFound
	}
	return nil
}

// TouchLastUsed sets lastUsedAt and lastUsedIP. Called by the auth
// middleware with the token's ID, so no tenant filter is needed.
func (s *MongoStorage) TouchLastUsed(ctx context.Context, id bson.ObjectID, at time.Time, ip string) error {
	set := bson.D{{Key: "lastUsedAt", Value: at}}
	if ip != "" {
		set = append(set, bson.E{Key: "lastUsedIP", Value: ip})
	}
	_, err := s.coll.UpdateOne(ctx, bson.D{{Key: "_id", Value: id}}, bson.D{{Key: "$set", Value: set}})
	if err != nil {
		return fmt.Errorf("touch api token: %w", err)
	}
	return nil
}

// RevokeRun revokes the run's tokens of tenantID.
func (s *MongoStorage) RevokeRun(ctx context.Context, tenantID, runID string, at time.Time) error {
	_, err := s.coll.UpdateMany(ctx,
		// only tokens issued up to at: a requeued run can be leased again at once,
		// and the new runner's fresh token must survive (HERO-180 review)
		bson.D{{Key: "tenantID", Value: tenantID}, {Key: "runID", Value: runID}, {Key: fieldRevokedAt, Value: nil},
			{Key: "createdAt", Value: bson.D{{Key: "$lte", Value: at}}}},
		bson.D{{Key: "$set", Value: bson.D{{Key: fieldRevokedAt, Value: at}}}})
	if err != nil {
		return fmt.Errorf("revoke run tokens: %w", err)
	}
	return nil
}

// EnsureIndexes creates the unique hash index and the per-tenant listing index.
func (s *MongoStorage) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "hash", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "createdAt", Value: -1}}},
		// Run tokens (HERO-165) expire by themselves: only documents with
		// expiresAt are touched; personal tokens have none.
		{Keys: bson.D{{Key: "expiresAt", Value: 1}}, Options: options.Index().SetName("run_token_ttl").SetExpireAfterSeconds(0)},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "runID", Value: 1}}, Options: options.Index().SetSparse(true)},
		// OAuth refresh lookups (HERO-266); only OAuth tokens carry the field.
		{Keys: bson.D{{Key: "refreshHash", Value: 1}}, Options: options.Index().SetUnique(true).SetSparse(true)},
	})
	if err != nil {
		return fmt.Errorf("ensure api token indexes: %w", err)
	}
	return nil
}

// RevokeStale revokes the tenant's open tokens last used before `before`,
// or never used and created before it. Run tokens are left alone: they
// expire on their own within a day.
func (s *MongoStorage) RevokeStale(ctx context.Context, before, at time.Time) (int, error) {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: fieldRevokedAt, Value: nil},
		{Key: "runID", Value: bson.D{{Key: "$exists", Value: false}}},
		{Key: "purpose", Value: bson.D{{Key: "$ne", Value: apitoken.PurposeComputer}}},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: "lastUsedAt", Value: bson.D{{Key: "$lt", Value: before}}}},
			bson.D{{Key: "lastUsedAt", Value: nil}, {Key: "createdAt", Value: bson.D{{Key: "$lt", Value: before}}}},
		}},
	})
	res, err := s.coll.UpdateMany(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: fieldRevokedAt, Value: at}}}})
	if err != nil {
		return 0, fmt.Errorf("revoke stale api tokens: %w", err)
	}
	return int(res.ModifiedCount), nil
}

// Rotate swaps an OAuth token's values in one atomic update (HERO-266). The
// filter on the old refresh hash makes each refresh value work once.
func (s *MongoStorage) Rotate(ctx context.Context, r *apitoken.Rotation) error {
	res, err := s.coll.UpdateOne(ctx, bson.D{
		{Key: "refreshHash", Value: r.OldRefreshHash},
		{Key: "oauthClientID", Value: r.ClientID},
		{Key: fieldRevokedAt, Value: nil},
		{Key: "expiresAt", Value: bson.D{{Key: "$gt", Value: r.Now}}},
	}, bson.D{{Key: "$set", Value: bson.D{
		{Key: "hash", Value: r.Hash}, {Key: "refreshHash", Value: r.RefreshHash}, {Key: "prefix", Value: r.Prefix},
		{Key: "accessExpiresAt", Value: r.AccessExpires}, {Key: "expiresAt", Value: r.RefreshExpires},
	}}})
	if err != nil {
		return fmt.Errorf("rotate api token: %w", err)
	}
	if res.MatchedCount == 0 {
		return apitoken.ErrTokenNotFound
	}
	return nil
}

// RunTokenIDs lists the ids of every token minted for the run, revoked or
// not (HERO-288): claims the run's agent took are held under these ids.
func (s *MongoStorage) RunTokenIDs(ctx context.Context, tenantID, runID string) ([]string, error) {
	cur, err := s.coll.Find(ctx, bson.D{{Key: "tenantID", Value: tenantID}, {Key: "runID", Value: runID}},
		options.Find().SetProjection(bson.D{{Key: "_id", Value: 1}}).SetLimit(50))
	if err != nil {
		return nil, fmt.Errorf("find run tokens: %w", err)
	}
	var docs []struct {
		ID bson.ObjectID `bson:"_id"`
	}
	if err := cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("decode run tokens: %w", err)
	}
	ids := make([]string, 0, len(docs))
	for _, d := range docs {
		ids = append(ids, d.ID.Hex())
	}
	return ids, nil
}
