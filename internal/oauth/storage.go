// Package oauth — storage.go keeps clients and codes in MongoDB. These are
// not tenant data (a client is registered before anyone signs in), so the
// collections have no tenantID filter; a code carries the tenant it was
// issued for.
package oauth

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// Storage persists clients and codes.
type Storage interface {
	CreateClient(ctx context.Context, c *Client) error
	FindClient(ctx context.Context, clientID string) (*Client, error)
	CreateCode(ctx context.Context, c *Code) error
	// TakeCode finds and deletes a code in one step, so it works once.
	TakeCode(ctx context.Context, hash string) (*Code, error)
	// CountPending counts clients no user has approved yet (they carry an
	// expiresAt): the registration cap is checked against it.
	CountPending(ctx context.Context) (int64, error)
	// MarkClientUsed clears the client's expiry once a code was issued.
	MarkClientUsed(ctx context.Context, clientID string) error
	EnsureIndexes(ctx context.Context) error
}

// ErrNotFound is returned for unknown clients and codes.
var ErrNotFound = errx.NotFound("oauth record not found")

// MongoStorage implements Storage.
type MongoStorage struct {
	clients *mongo.Collection
	codes   *mongo.Collection
}

var _ Storage = (*MongoStorage)(nil)

// NewMongoStorage creates the storage.
func NewMongoStorage(s *mg.Session) *MongoStorage {
	return &MongoStorage{clients: s.Collection("oauthClients"), codes: s.Collection("oauthCodes")}
}

// EnsureIndexes: unique client ids and code hashes; codes expire by TTL.
func (s *MongoStorage) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.clients, []mongo.IndexModel{
		{Keys: bson.D{{Key: "clientID", Value: 1}}, Options: options.Index().SetUnique(true)},
		// TTL for clients nobody approved; documents without expiresAt stay.
		{Keys: bson.D{{Key: "expiresAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
	}); err != nil {
		return fmt.Errorf("oauth client indexes: %w", err)
	}
	if _, err := mg.EnsureIndexes(ctx, s.codes, []mongo.IndexModel{
		{Keys: bson.D{{Key: "hash", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "expiresAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
	}); err != nil {
		return fmt.Errorf("oauth code indexes: %w", err)
	}
	return nil
}

// CreateClient stores a client.
func (s *MongoStorage) CreateClient(ctx context.Context, c *Client) error {
	res, err := s.clients.InsertOne(ctx, c)
	if err != nil {
		return fmt.Errorf("insert oauth client: %w", err)
	}
	if oid, ok := res.InsertedID.(bson.ObjectID); ok {
		c.ID = oid
	}
	return nil
}

// FindClient loads a client by its public id.
func (s *MongoStorage) FindClient(ctx context.Context, clientID string) (*Client, error) {
	var c Client
	err := s.clients.FindOne(ctx, bson.D{{Key: "clientID", Value: clientID}}).Decode(&c)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find oauth client: %w", err)
	}
	return &c, nil
}

// CreateCode stores a code.
func (s *MongoStorage) CreateCode(ctx context.Context, c *Code) error {
	if _, err := s.codes.InsertOne(ctx, c); err != nil {
		return fmt.Errorf("insert oauth code: %w", err)
	}
	return nil
}

// TakeCode atomically removes and returns an unexpired code.
func (s *MongoStorage) TakeCode(ctx context.Context, hash string) (*Code, error) {
	var c Code
	err := s.codes.FindOneAndDelete(ctx, bson.D{
		{Key: "hash", Value: hash},
		{Key: "expiresAt", Value: bson.D{{Key: "$gt", Value: utc.Now()}}},
	}).Decode(&c)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("take oauth code: %w", err)
	}
	return &c, nil
}

// CountPending counts clients still waiting for a first approval.
func (s *MongoStorage) CountPending(ctx context.Context) (int64, error) {
	n, err := s.clients.CountDocuments(ctx, bson.D{{Key: "expiresAt", Value: bson.D{{Key: "$exists", Value: true}}}})
	if err != nil {
		return 0, fmt.Errorf("count pending oauth clients: %w", err)
	}
	return n, nil
}

// MarkClientUsed removes the expiry so an approved client is kept.
func (s *MongoStorage) MarkClientUsed(ctx context.Context, clientID string) error {
	_, err := s.clients.UpdateOne(ctx, bson.D{{Key: "clientID", Value: clientID}},
		bson.D{{Key: "$unset", Value: bson.D{{Key: "expiresAt", Value: ""}}}})
	if err != nil {
		return fmt.Errorf("mark oauth client used: %w", err)
	}
	return nil
}
