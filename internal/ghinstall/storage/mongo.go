// Package storage keeps GitHub App installation bindings in MongoDB
// (github_app_installations; github_installations belongs to the GitHub
// integration that was removed and still holds its old data).
package storage

import (
	"context"
	"errors"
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
	}, {Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "ownerID", Value: 1}}}}
	if _, err := mg.EnsureIndexes(ctx, s.coll, idx); err != nil {
		return fmt.Errorf("ensure github installation indexes: %w", err)
	}
	return nil
}

// Save replaces a binding only for the workspace and person that own it.
// The unique installation index rejects an attempted change of owner.
func (s *Mongo) Save(ctx context.Context, in *ghinstall.Installation) error {
	filter := bson.D{{Key: "installationID", Value: in.InstallationID}, {Key: "tenantID", Value: in.TenantID}}
	row := *in
	row.OwnerID = in.Owner()
	if row.OwnerID == row.TenantID {
		// Legacy bindings belonged to the personal tenant's owner.
		filter = append(filter, bson.E{Key: "ownerID", Value: bson.D{{Key: "$in", Value: bson.A{row.OwnerID, nil, ""}}}})
	} else {
		filter = append(filter, bson.E{Key: "ownerID", Value: row.OwnerID})
	}
	_, err := s.coll.ReplaceOne(ctx, filter, &row, options.Replace().SetUpsert(true))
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

// Find is a cross-tenant read, see ghinstall.Storage.
func (s *Mongo) Find(ctx context.Context, installationID int64) (*ghinstall.Installation, error) {
	var in ghinstall.Installation
	err := s.coll.FindOne(ctx, bson.D{{Key: "installationID", Value: installationID}}).Decode(&in)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil //nolint:nilnil // not bound is a normal answer
	}
	if err != nil {
		return nil, fmt.Errorf("find github installation: %w", err)
	}
	return &in, nil
}

// AccountsOf implements ghinstall.Storage.
func (s *Mongo) AccountsOf(ctx context.Context, tenantID, person string) ([]string, error) {
	cur, err := s.coll.Find(ctx, bson.D{{Key: "tenantID", Value: tenantID}, {Key: "ownerID", Value: person}}, options.Find().SetSort(bson.D{{Key: "accountLogin", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find the person's github installations: %w", err)
	}
	var rows []ghinstall.Installation
	if err = cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode the person's github installations: %w", err)
	}
	out := make([]string, 0, len(rows))
	for i := range rows {
		out = append(out, rows[i].AccountLogin)
	}
	return out, nil
}

// Disconnect removes what person connected to a tenant they left, so another
// member can connect the same GitHub account. It returns how many there were.
func (s *Mongo) Disconnect(ctx context.Context, tenantID, person string) (int, error) {
	res, err := s.coll.DeleteMany(ctx, bson.D{{Key: "tenantID", Value: tenantID}, {Key: "ownerID", Value: person}})
	if err != nil {
		return 0, fmt.Errorf("remove the person's github installations: %w", err)
	}
	return int(res.DeletedCount), nil
}
