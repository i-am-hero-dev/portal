package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/mg"
)

var _ tasktier.Reads = (*ReadStorage)(nil)

// ReadStorage keeps the tier.yaml cache in "task_tier_reads": one row per
// project.
type ReadStorage struct {
	coll *mongo.Collection
}

// NewReadStorage creates the storage.
func NewReadStorage(session *mg.Session) *ReadStorage {
	return &ReadStorage{coll: session.Collection("task_tier_reads")}
}

// Get returns the project's cache row.
func (s *ReadStorage) Get(ctx context.Context, projectID bson.ObjectID) (*tasktier.RepoRead, error) {
	f, err := tenantFilter(ctx, bson.D{{Key: "projectID", Value: projectID}})
	if err != nil {
		return nil, err
	}
	var row tasktier.RepoRead
	err = s.coll.FindOne(ctx, f).Decode(&row)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, tasktier.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find tier file cache: %w", err)
	}
	return &row, nil
}

// Put replaces the project's cache row.
func (s *ReadStorage) Put(ctx context.Context, r *tasktier.RepoRead) error {
	f, err := tenantFilter(ctx, bson.D{{Key: "projectID", Value: r.ProjectID}})
	if err != nil {
		return err
	}
	if _, err := s.coll.ReplaceOne(ctx, f, r, options.Replace().SetUpsert(true)); err != nil {
		return fmt.Errorf("put tier file cache: %w", err)
	}
	return nil
}

// Delete drops the project's cache row.
func (s *ReadStorage) Delete(ctx context.Context, projectID bson.ObjectID) error {
	f, err := tenantFilter(ctx, bson.D{{Key: "projectID", Value: projectID}})
	if err != nil {
		return err
	}
	if _, err := s.coll.DeleteOne(ctx, f); err != nil {
		return fmt.Errorf("delete tier file cache: %w", err)
	}
	return nil
}

// Invalidate zeroes checkedAt of every row of repo, in every tenant: a webhook
// names a repo, not a tenant, and the only effect is an earlier re-read.
func (s *ReadStorage) Invalidate(ctx context.Context, repo string) error {
	_, err := s.coll.UpdateMany(ctx, bson.D{{Key: "repo", Value: repo}}, bson.D{{Key: "$unset", Value: bson.D{{Key: "checkedAt", Value: ""}}}})
	if err != nil {
		return fmt.Errorf("invalidate tier file cache: %w", err)
	}
	return nil
}

// EnsureIndexes: one row per tenant and project; repo for invalidation.
func (s *ReadStorage) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "repo", Value: 1}}},
	})
	if err != nil {
		return fmt.Errorf("task tier read indexes: %w", err)
	}
	return nil
}
