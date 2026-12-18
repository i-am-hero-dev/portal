// Package storage keeps GitHub App installation bindings in MongoDB
// (github_app_installations; github_installations belongs to the GitHub
// integration removed in dc2615c and still holds its old data).
package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/pkg/mg"
)

var _ ghinstall.Storage = (*Mongo)(nil)

// Mongo is the MongoDB storage of installation bindings.
type Mongo struct{ coll *mongo.Collection }

// New creates the storage on the session's database.
func New(ses *mg.Session) *Mongo { return &Mongo{coll: ses.Collection("github_app_installations")} }

// EnsureIndexes: an installation is bound to one tenant.
func (s *Mongo) EnsureIndexes(ctx context.Context) error {
	idx := []mongo.IndexModel{{
		Keys:    bson.D{{Key: "installationID", Value: 1}},
		Options: options.Index().SetUnique(true),
	}}
	if _, err := mg.EnsureIndexes(ctx, s.coll, idx); err != nil {
		return fmt.Errorf("ensure github installation indexes: %w", err)
	}
	return nil
}

// Save upserts the binding keyed by (installation, tenant). If another tenant
// already holds the installation the filter does not match, the upsert tries
// to insert, and the unique index on installationID rejects it: that is the
// "no rebind to another tenant" rule enforced by the database, so it holds
// even when two binds race.
func (s *Mongo) Save(ctx context.Context, in *ghinstall.Installation) error {
	filter := bson.D{{Key: "installationID", Value: in.InstallationID}, {Key: "tenantID", Value: in.TenantID}}
	_, err := s.coll.ReplaceOne(ctx, filter, in, options.Replace().SetUpsert(true))
	if mongo.IsDuplicateKeyError(err) {
		return ghinstall.ErrAlreadyBound
	}
	if err != nil {
		return fmt.Errorf("save github installation: %w", err)
	}
	return nil
}

// Tenants is a cross-tenant read for signed GitHub deliveries only.
func (s *Mongo) Tenants(ctx context.Context, installationID int64) ([]string, error) {
	cur, err := s.coll.Find(ctx, bson.D{{Key: "installationID", Value: installationID}})
	if err != nil {
		return nil, fmt.Errorf("find github installation: %w", err)
	}
	var rows []ghinstall.Installation
	if err = cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode github installation: %w", err)
	}
	out := make([]string, 0, len(rows))
	for i := range rows {
		out = append(out, rows[i].TenantID)
	}
	return out, nil
}
