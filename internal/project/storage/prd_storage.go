// Package storage — prd_storage.go keeps the current PRD on the project
// document and its saved versions in "project_prd_versions" (append-only).
package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

var _ project.PRDStorage = (*PRDMongoStorage)(nil)

// PRDMongoStorage implements project.PRDStorage.
type PRDMongoStorage struct {
	projects *mongo.Collection
	versions *mongo.Collection
	timeFn   func() time.Time
}

// NewPRDMongoStorage creates the storage.
func NewPRDMongoStorage(session *mg.Session) *PRDMongoStorage {
	return &PRDMongoStorage{
		projects: session.Collection(collectionName),
		versions: session.Collection("project_prd_versions"),
		timeFn:   utc.DefaultTimeFn(),
	}
}

// SetTimeFn sets the clock for tests.
func (s *PRDMongoStorage) SetTimeFn(fn func() time.Time) { s.timeFn = fn }

// SetPRD sets only the PRD fields, so a PRD save and an ordinary project
// edit (which $sets its own field list) never overwrite each other. The
// filter on prdUpdatedAt makes it compare-and-set: two saves started from
// the same PRD cannot both win (a nil prev matches a missing or null field).
func (s *PRDMongoStorage) SetPRD(ctx context.Context, p *model.Project, prev *time.Time) error {
	p.UpdatedAt = s.timeFn()
	var prevV any
	if prev != nil {
		prevV = *prev
	}
	filter := areascope.ProjectFilter(ctx, mg.MustWithTenant(ctx, bson.D{
		{Key: "_id", Value: p.ID}, {Key: "prdUpdatedAt", Value: prevV},
	}))
	update := bson.D{{Key: "$set", Value: bson.D{
		{Key: "prd", Value: p.PRD},
		{Key: "prdUpdatedAt", Value: p.PRDUpdatedAt},
		{Key: "updatedAt", Value: p.UpdatedAt},
	}}}
	res, err := s.projects.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("set project prd: %w", err)
	}
	if res.MatchedCount == 0 {
		// The project was found a moment ago, so a miss means the PRD moved.
		return project.ErrPRDChanged
	}
	return nil
}

// SetDraft replaces the draft on the project. ProposedAt is cut to
// milliseconds (what Mongo keeps), so the draft token on the page matches
// the stored one.
func (s *PRDMongoStorage) SetDraft(ctx context.Context, projectID bson.ObjectID, d *model.PRDDraft) error {
	filter := areascope.ProjectFilter(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: projectID}}))
	d.ProposedAt = s.timeFn().Truncate(time.Millisecond)
	update := bson.D{{Key: "$set", Value: bson.D{{Key: "prdDraft", Value: d}}}}
	res, err := s.projects.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("set prd draft: %w", err)
	}
	if res.MatchedCount == 0 {
		return project.ErrProjectNotFound
	}
	return nil
}

// ClearDraft removes the draft only while it is the one proposed at
// proposedAt, so a draft that arrived in between is kept.
func (s *PRDMongoStorage) ClearDraft(ctx context.Context, projectID bson.ObjectID, proposedAt time.Time) (bool, error) {
	filter := areascope.ProjectFilter(ctx, mg.MustWithTenant(ctx, bson.D{
		{Key: "_id", Value: projectID}, {Key: "prdDraft.proposedAt", Value: proposedAt},
	}))
	res, err := s.projects.UpdateOne(ctx, filter, bson.D{{Key: "$unset", Value: bson.D{{Key: "prdDraft", Value: ""}}}})
	if err != nil {
		return false, fmt.Errorf("clear prd draft: %w", err)
	}
	return res.ModifiedCount > 0, nil
}

// DeleteVersion removes one version (used when the PRD save after it failed).
func (s *PRDMongoStorage) DeleteVersion(ctx context.Context, id bson.ObjectID) error {
	if _, err := s.versions.DeleteOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}})); err != nil {
		return fmt.Errorf("delete prd version: %w", err)
	}
	return nil
}

// CreateVersion appends one version; ChangedAt is set here.
func (s *PRDMongoStorage) CreateVersion(ctx context.Context, v *model.PRDVersion) error {
	v.ChangedAt = s.timeFn()
	res, err := s.versions.InsertOne(ctx, v)
	if err != nil {
		return fmt.Errorf("insert prd version: %w", err)
	}
	if oid, ok := res.InsertedID.(bson.ObjectID); ok {
		v.ID = oid
	}
	return nil
}

// FindVersions returns the newest versions first.
func (s *PRDMongoStorage) FindVersions(ctx context.Context, projectID bson.ObjectID, limit int64) ([]*model.PRDVersion, error) {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "projectID", Value: projectID}})
	opts := options.Find().SetSort(bson.D{{Key: "changedAt", Value: -1}, {Key: "_id", Value: -1}}).SetLimit(limit)
	cur, err := s.versions.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find prd versions: %w", err)
	}
	out := []*model.PRDVersion{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode prd versions: %w", err)
	}
	return out, nil
}

// EnsureIndexes creates the listing index.
func (s *PRDMongoStorage) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.versions, []mongo.IndexModel{{
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1}, {Key: "changedAt", Value: -1}},
	}})
	if err != nil {
		return fmt.Errorf("ensure prd version indexes: %w", err)
	}
	return nil
}
