package storage

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// ErrNoRunDefault: the project has no run defaults.
var ErrNoRunDefault = errx.NotFound("no run defaults for this project")

// DefaultStorage keeps projects' run defaults in "run_defaults" (HERO-196).
type DefaultStorage struct {
	coll *mongo.Collection
}

// NewDefaultStorage creates the storage.
func NewDefaultStorage(session *mg.Session) *DefaultStorage {
	return &DefaultStorage{coll: session.Collection("run_defaults")}
}

// ErrDefaultChanged: somebody saved or removed the row after it was read.
var ErrDefaultChanged = errors.New("the run defaults changed meanwhile")

// Put sets the session tenant's defaults of a project, whatever is stored.
func (s *DefaultStorage) Put(ctx context.Context, d *model.RunDefault) error {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "projectID", Value: d.ProjectID}})
	if _, err := s.coll.ReplaceOne(ctx, filter, d, options.Replace().SetUpsert(true)); err != nil {
		return fmt.Errorf("put run defaults: %w", err)
	}
	return nil
}

// Replace stores d over old, the row it was made from (nil: there was none),
// or returns ErrDefaultChanged when that is not the stored row any more. A row
// holds settings of several people, so a save built on an older row would
// bring back what another of them just turned off.
func (s *DefaultStorage) Replace(ctx context.Context, d, old *model.RunDefault) error {
	d.Rev = bson.NewObjectID()
	if old == nil {
		d.TenantID = tenant.MustGet(ctx)
		_, err := s.coll.InsertOne(ctx, d)
		if mongo.IsDuplicateKeyError(err) {
			return ErrDefaultChanged
		}
		if err != nil {
			return fmt.Errorf("insert run defaults: %w", err)
		}
		return nil
	}
	res, err := s.coll.ReplaceOne(ctx, unchanged(ctx, old), d)
	if err != nil {
		return fmt.Errorf("replace run defaults: %w", err)
	}
	if res.MatchedCount == 0 {
		return ErrDefaultChanged
	}
	return nil
}

// Delete removes old, or returns ErrDefaultChanged as Replace does.
func (s *DefaultStorage) Delete(ctx context.Context, old *model.RunDefault) error {
	res, err := s.coll.DeleteOne(ctx, unchanged(ctx, old))
	if err != nil {
		return fmt.Errorf("delete run defaults: %w", err)
	}
	if res.DeletedCount == 0 {
		return ErrDefaultChanged
	}
	return nil
}

// unchanged matches old as it was read. A row last saved before rows had a
// revision has none, which null matches.
func unchanged(ctx context.Context, old *model.RunDefault) bson.D {
	var rev any
	if !old.Rev.IsZero() {
		rev = old.Rev
	}
	return mg.MustWithTenant(ctx, bson.D{{Key: "projectID", Value: old.ProjectID}, {Key: "rev", Value: rev}})
}

// List returns the session tenant's defaults by project key.
func (s *DefaultStorage) List(ctx context.Context) ([]*model.RunDefault, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{}), options.Find().SetSort(bson.D{{Key: "projectKey", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("list run defaults: %w", err)
	}
	out := []*model.RunDefault{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode run defaults: %w", err)
	}
	return out, nil
}

// WithAutoMergeAnywhere returns the rows with auto-merge on, of all tenants: tenant and
// project only. For the waiter's own sweep, never for a request.
func (s *DefaultStorage) WithAutoMergeAnywhere(ctx context.Context) ([]*model.RunDefault, error) {
	cur, err := s.coll.Find(ctx, bson.D{{Key: "autoMerge", Value: true}}, options.Find().SetProjection(bson.D{{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find the projects with auto-merge: %w", err)
	}
	var out []*model.RunDefault
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode the projects with auto-merge: %w", err)
	}
	return out, nil
}

// ForProject returns the session tenant's defaults of a project.
func (s *DefaultStorage) ForProject(ctx context.Context, projectID bson.ObjectID) (*model.RunDefault, error) {
	if tenant.Get(ctx) == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	var d model.RunDefault
	err := s.coll.FindOne(ctx, mg.WithTenant(ctx, bson.D{{Key: "projectID", Value: projectID}})).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNoRunDefault
	}
	if err != nil {
		return nil, fmt.Errorf("get run defaults: %w", err)
	}
	return &d, nil
}

// ForProjects returns the session tenant's defaults of the given projects in
// one query; a project without defaults is missing from the map.
func (s *DefaultStorage) ForProjects(ctx context.Context, projectIDs []bson.ObjectID) (map[bson.ObjectID]*model.RunDefault, error) {
	if tenant.Get(ctx) == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	out := map[bson.ObjectID]*model.RunDefault{}
	if len(projectIDs) == 0 {
		return out, nil
	}
	cur, err := s.coll.Find(ctx, mg.WithTenant(ctx, bson.D{{Key: "projectID", Value: bson.D{{Key: "$in", Value: projectIDs}}}}))
	if err != nil {
		return nil, fmt.Errorf("find run defaults: %w", err)
	}
	var rows []*model.RunDefault
	if err := cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode run defaults: %w", err)
	}
	for _, r := range rows {
		out[r.ProjectID] = r
	}
	return out, nil
}

// EnsureIndexes: one row per tenant and project.
func (s *DefaultStorage) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1}}, Options: options.Index().SetUnique(true)},
	})
	if err != nil {
		return fmt.Errorf("run defaults indexes: %w", err)
	}
	return nil
}

// LendsGitHub implements ghinstall.Lending: person's own part of the project's
// row. It is asked from workflows too, so the tenant is explicit.
func (s *DefaultStorage) LendsGitHub(ctx context.Context, tenantID, person string, projectID bson.ObjectID, repo string) (bool, error) {
	row, err := s.ForProject(tenant.Set(ctx, tenantID), projectID)
	if errors.Is(err, ErrNoRunDefault) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return slices.Contains(row.For(person).LendRepos, strings.ToLower(repo)), nil
}
