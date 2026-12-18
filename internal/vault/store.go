package vault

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
)

// ErrNotFound: no such vault in this tenant (or the token/code is unknown).
var ErrNotFound = errx.NotFound("vault not found")

// Store keeps vaults in the "vaults" collection. Calls made for a person or
// agent are tenant-scoped (MustWithTenant); the calls a machine makes with
// its enroll code or source token find the vault by that hash across tenants,
// because the machine has no session — the hash is the credential.
type Store struct {
	coll *mongo.Collection
}

// NewStore wraps the vaults collection.
func NewStore(coll *mongo.Collection) *Store { return &Store{coll: coll} }

// EnsureIndexes: one name per tenant; lookups by enroll code and token hash.
func (s *Store) EnsureIndexes(ctx context.Context) error {
	partial := func(field string) *options.IndexOptionsBuilder {
		return options.Index().SetPartialFilterExpression(bson.D{{Key: field, Value: bson.D{{Key: "$type", Value: "string"}}}})
	}
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "name", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "enrollHash", Value: 1}}, Options: partial("enrollHash")},
		{Keys: bson.D{{Key: "tokenHash", Value: 1}}, Options: partial("tokenHash")},
	})
	if err != nil {
		return fmt.Errorf("vault indexes: %w", err)
	}
	return nil
}

// Insert adds a vault; a taken name → Conflict.
func (s *Store) Insert(ctx context.Context, v *Vault) error {
	if _, err := s.coll.InsertOne(ctx, v); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return errx.Conflict(fmt.Sprintf("vault %q already exists", v.Name))
		}
		return fmt.Errorf("insert vault: %w", err)
	}
	return nil
}

// ByName finds a vault of the current tenant.
func (s *Store) ByName(ctx context.Context, name string) (*Vault, error) {
	return s.findOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "name", Value: name}}))
}

// List returns the current tenant's vaults by name.
func (s *Store) List(ctx context.Context) ([]*Vault, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{}), options.Find().SetSort(bson.D{{Key: "name", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("list vaults: %w", err)
	}
	var out []*Vault
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode vaults: %w", err)
	}
	return out, nil
}

// SetEnrollCode stores a new pending enroll code for a vault of the tenant.
func (s *Store) SetEnrollCode(ctx context.Context, id bson.ObjectID, hash string, exp time.Time) error {
	return s.update(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}}),
		bson.D{{Key: "$set", Value: bson.D{{Key: "enrollHash", Value: hash}, {Key: "enrollExpires", Value: exp}}}})
}

// SetDisabled turns a vault of the tenant off (links stop, beats refused).
func (s *Store) SetDisabled(ctx context.Context, id bson.ObjectID, disabled bool) error {
	return s.update(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}}),
		bson.D{{Key: "$set", Value: bson.D{{Key: "disabled", Value: disabled}}}})
}

// Enroll spends an enroll code: one conditional update swaps the code for the
// new token hash, so a code works once and the old token stops working.
func (s *Store) Enroll(ctx context.Context, codeHash, tokenHash string, now time.Time) (*Vault, error) {
	filter := bson.D{{Key: "enrollHash", Value: codeHash}, {Key: "enrollExpires", Value: bson.D{{Key: "$gt", Value: now}}}, {Key: "disabled", Value: false}}
	upd := bson.D{
		{Key: "$set", Value: bson.D{{Key: "tokenHash", Value: tokenHash}}},
		// baseURL is unset too: the next heartbeat pins the (maybe new) URL.
		{Key: "$unset", Value: bson.D{{Key: "enrollHash", Value: ""}, {Key: "enrollExpires", Value: ""}, {Key: "baseURL", Value: ""}}},
	}
	var v Vault
	err := s.coll.FindOneAndUpdate(ctx, filter, upd, options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&v)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("enroll vault: %w", err)
	}
	return &v, nil
}

// ByToken finds the enabled vault a source token belongs to.
func (s *Store) ByToken(ctx context.Context, tokenHash string) (*Vault, error) {
	return s.findOne(ctx, bson.D{{Key: "tokenHash", Value: tokenHash}, {Key: "disabled", Value: false}})
}

// SaveBeat records a heartbeat and the proxy's public URL.
func (s *Store) SaveBeat(ctx context.Context, id bson.ObjectID, baseURL string, hb Heartbeat) error {
	return s.update(ctx, bson.D{{Key: "_id", Value: id}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "baseURL", Value: baseURL}, {Key: "beat", Value: hb}}}})
}

func (s *Store) findOne(ctx context.Context, filter bson.D) (*Vault, error) {
	var v Vault
	err := s.coll.FindOne(ctx, filter).Decode(&v)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find vault: %w", err)
	}
	return &v, nil
}

func (s *Store) update(ctx context.Context, filter, upd bson.D) error {
	res, err := s.coll.UpdateOne(ctx, filter, upd)
	if err != nil {
		return fmt.Errorf("update vault: %w", err)
	}
	if res.MatchedCount == 0 {
		return ErrNotFound
	}
	return nil
}
