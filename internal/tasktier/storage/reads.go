package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/mg"
)

var (
	_ tasktier.Reads     = (*ReadStorage)(nil)
	_ tasktier.ReadBatch = (*ReadStorage)(nil)
)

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

// GetMany returns the cache rows of the given projects in one query; a
// project without a row is missing from the map.
func (s *ReadStorage) GetMany(ctx context.Context, projectIDs []bson.ObjectID) (map[bson.ObjectID]*tasktier.RepoRead, error) {
	out := map[bson.ObjectID]*tasktier.RepoRead{}
	if len(projectIDs) == 0 {
		return out, nil
	}
	f, err := tenantFilter(ctx, bson.D{{Key: "projectID", Value: bson.D{{Key: "$in", Value: projectIDs}}}})
	if err != nil {
		return nil, err
	}
	cur, err := s.coll.Find(ctx, f)
	if err != nil {
		return nil, fmt.Errorf("find tier file caches: %w", err)
	}
	var rows []tasktier.RepoRead
	if err := cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode tier file caches: %w", err)
	}
	for i := range rows {
		out[rows[i].ProjectID] = &rows[i]
	}
	return out, nil
}

// Replace stores r if the row is still old: its last check and its pushed head
// are what the read of r started from.
func (s *ReadStorage) Replace(ctx context.Context, old, r *tasktier.RepoRead) (bool, error) {
	if old == nil {
		return s.insert(ctx, r)
	}
	f, err := tenantFilter(ctx, bson.D{
		{Key: "projectID", Value: r.ProjectID},
		{Key: "checkedAt", Value: orMissing(old.CheckedAt, old.CheckedAt.IsZero())},
		{Key: "pushedSHA", Value: orMissing(old.PushedSHA, old.PushedSHA == "")},
	})
	if err != nil {
		return false, err
	}
	res, err := s.coll.ReplaceOne(ctx, f, r)
	if err != nil {
		return false, fmt.Errorf("replace tier file cache: %w", err)
	}
	return res.MatchedCount == 1, nil
}

// insert stores the project's first row; false when somebody else was first.
func (s *ReadStorage) insert(ctx context.Context, r *tasktier.RepoRead) (bool, error) {
	if _, err := tenantFilter(ctx, bson.D{}); err != nil {
		return false, err
	}
	_, err := s.coll.InsertOne(ctx, r)
	if mongo.IsDuplicateKeyError(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("insert tier file cache: %w", err)
	}
	return true, nil
}

// orMissing matches value, and for an empty one also a row without the field.
func orMissing(value any, empty bool) any {
	if !empty {
		return value
	}
	return bson.D{{Key: "$in", Value: bson.A{nil, value}}}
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

// MarkPushed sets the pushed head of every row of repo, in every tenant: a
// webhook names a repo, not a tenant, and the only effect is an earlier re-read.
func (s *ReadStorage) MarkPushed(ctx context.Context, repo, sha string, at time.Time) error {
	set := bson.D{{Key: "pushedSHA", Value: sha}, {Key: "pushedAt", Value: at}}
	_, err := s.coll.UpdateMany(ctx, bson.D{{Key: "repo", Value: repo}}, bson.D{{Key: "$set", Value: set}})
	if err != nil {
		return fmt.Errorf("mark tier file cache as pushed: %w", err)
	}
	return nil
}

// EnsureIndexes: one row per tenant and project; repo for MarkPushed.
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
