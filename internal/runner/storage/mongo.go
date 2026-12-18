// Package storage persists runners in MongoDB ("runners") and pairings in
// Redis.
package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

var _ runner.Storage = (*MongoStorage)(nil)

// MongoStorage implements runner.Storage.
type MongoStorage struct {
	coll *mongo.Collection
}

// NewMongoStorage creates the storage on the "runners" collection.

// fieldRevokedAt is the runner field set when the owner revokes it.
const fieldRevokedAt = "revokedAt"

func NewMongoStorage(session *mg.Session) *MongoStorage {
	return &MongoStorage{coll: session.Collection("runners")}
}

// Create inserts a runner.
func (s *MongoStorage) Create(ctx context.Context, r *model.Runner) error {
	res, err := s.coll.InsertOne(ctx, r)
	if err != nil {
		return fmt.Errorf("insert runner: %w", err)
	}
	if oid, ok := res.InsertedID.(bson.ObjectID); ok {
		r.ID = oid
	}
	return nil
}

// FindByTenant lists the tenant's runners, revoked included, newest first.
func (s *MongoStorage) FindByTenant(ctx context.Context) ([]*model.Runner, error) {
	return s.find(ctx, bson.D{})
}

// FindActive lists the tenant's runners that are not revoked, newest first.
// Revoked ones are not read at all (HERO-245).
func (s *MongoStorage) FindActive(ctx context.Context) ([]*model.Runner, error) {
	return s.find(ctx, bson.D{{Key: fieldRevokedAt, Value: nil}})
}

// FindRevoked lists the tenant's revoked runners, newest first.
func (s *MongoStorage) FindRevoked(ctx context.Context) ([]*model.Runner, error) {
	return s.find(ctx, bson.D{{Key: fieldRevokedAt, Value: bson.D{{Key: "$ne", Value: nil}}}})
}

// CountRevoked counts the tenant's revoked runners without loading them.
func (s *MongoStorage) CountRevoked(ctx context.Context) (int, error) {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: fieldRevokedAt, Value: bson.D{{Key: "$ne", Value: nil}}}})
	n, err := s.coll.CountDocuments(ctx, filter)
	if err != nil {
		return 0, fmt.Errorf("count revoked runners: %w", err)
	}
	return int(n), nil
}

// find lists runners newest first. _id breaks ties: two machines paired in
// the same millisecond would otherwise come back in any order.
func (s *MongoStorage) find(ctx context.Context, extra bson.D) ([]*model.Runner, error) {
	filter := mg.MustWithTenant(ctx, extra)
	cur, err := s.coll.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}))
	if err != nil {
		return nil, fmt.Errorf("find runners: %w", err)
	}
	out := []*model.Runner{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode runners: %w", err)
	}
	return out, nil
}

// FindActiveByHash finds a non-revoked runner by token hash. Not
// tenant-filtered on purpose: the token is what tells the tenant.
func (s *MongoStorage) FindActiveByHash(ctx context.Context, hash string) (*model.Runner, error) {
	var r model.Runner
	err := s.coll.FindOne(ctx, bson.D{{Key: "tokenHash", Value: hash}, {Key: fieldRevokedAt, Value: nil}}).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, runner.ErrInvalidToken
	}
	if err != nil {
		return nil, fmt.Errorf("find runner by hash: %w", err)
	}
	return &r, nil
}

// IsActive says whether a runner (by id) is not revoked.
func (s *MongoStorage) IsActive(ctx context.Context, id bson.ObjectID) (bool, error) {
	n, err := s.coll.CountDocuments(ctx, bson.D{{Key: "_id", Value: id}, {Key: fieldRevokedAt, Value: nil}})
	if err != nil {
		return false, fmt.Errorf("runner active: %w", err)
	}
	return n == 1, nil
}

// Revoke marks a runner of the current tenant revoked.
func (s *MongoStorage) Revoke(ctx context.Context, id bson.ObjectID, at time.Time) error {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}, {Key: fieldRevokedAt, Value: nil}})
	res, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: fieldRevokedAt, Value: at}}}})
	if err != nil {
		return fmt.Errorf("revoke runner: %w", err)
	}
	if res.MatchedCount == 0 {
		return runner.ErrNotFound
	}
	return nil
}

// Touch stores the reported status. The filter keeps revokedAt nil, so a
// hello racing a revoke cannot bring the runner back.
func (s *MongoStorage) Touch(ctx context.Context, id bson.ObjectID, st *model.Status, at time.Time) error {
	res, err := s.coll.UpdateOne(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: fieldRevokedAt, Value: nil}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "status", Value: st}, {Key: "lastSeenAt", Value: at}}}})
	if err != nil {
		return fmt.Errorf("touch runner: %w", err)
	}
	if res.MatchedCount == 0 {
		return runner.ErrInvalidToken
	}
	return nil
}

// RequestRemove queues a removal on a non-revoked runner of the session
// tenant; the same path twice is kept once (the last discard wins).
func (s *MongoStorage) RequestRemove(ctx context.Context, id bson.ObjectID, req model.RemoveRequest) error {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}, {Key: fieldRevokedAt, Value: nil}})
	// One update (an aggregation pipeline): drop any request for the same
	// path and append this one, so a double click queues it once (HERO-178
	// review). removeAt keeps the page polling until the runner answered.
	pipeline := mongo.Pipeline{{{Key: "$set", Value: bson.D{
		{Key: "remove", Value: bson.D{{Key: "$concatArrays", Value: bson.A{
			bson.D{{Key: "$filter", Value: bson.D{
				{Key: "input", Value: bson.D{{Key: "$ifNull", Value: bson.A{"$remove", bson.A{}}}}},
				{Key: "cond", Value: bson.D{{Key: "$ne", Value: bson.A{"$$this.path", req.Path}}}},
			}}},
			bson.A{bson.D{{Key: "path", Value: req.Path}, {Key: "discard", Value: req.Discard}}},
		}}}},
		{Key: "removeAt", Value: utc.Now()},
	}}}}
	res, err := s.coll.UpdateOne(ctx, filter, pipeline)
	if err != nil {
		return fmt.Errorf("request remove: %w", err)
	}
	if res.MatchedCount == 0 {
		return errx.NotFound("runner not found")
	}
	return nil
}

// TakeRemove returns and clears the queued removals of a runner (by id
// from its token), so each request is handed over once.
func (s *MongoStorage) TakeRemove(ctx context.Context, id bson.ObjectID) ([]model.RemoveRequest, error) {
	var r model.Runner
	err := s.coll.FindOneAndUpdate(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: fieldRevokedAt, Value: nil}, {Key: "remove.0", Value: bson.D{{Key: "$exists", Value: true}}}},
		bson.D{{Key: "$unset", Value: bson.D{{Key: "remove", Value: ""}}}}).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("take remove: %w", err)
	}
	return r.Remove, nil
}

// EnsureIndexes creates the unique token hash index and the listing index.
func (s *MongoStorage) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tokenHash", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "createdAt", Value: -1}}},
	})
	if err != nil {
		return fmt.Errorf("ensure runner indexes: %w", err)
	}
	return nil
}
