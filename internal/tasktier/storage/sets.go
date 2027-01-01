// Package storage keeps tier sets and the tier.yaml cache in MongoDB.
package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var (
	_ tasktier.Sets            = (*SetStorage)(nil)
	_ tasktier.ProjectRowBatch = (*SetStorage)(nil)
)

// SetStorage keeps the user's sets ("task_tier_user") and the projects' rows
// ("task_tier_projects"). Storage is called from web handlers and from Temporal
// activities, so it takes the tenant from ctx and refuses an empty one: with
// mg.WithTenant alone an empty tenant would match every tenant's rows.
type SetStorage struct {
	users    *mongo.Collection
	projects *mongo.Collection
}

// NewSetStorage creates the storage.
func NewSetStorage(session *mg.Session) *SetStorage {
	return &SetStorage{users: session.Collection("task_tier_user"), projects: session.Collection("task_tier_projects")}
}

// tenantFilter is the tenant-scoped filter, or an error without a tenant.
func tenantFilter(ctx context.Context, f bson.D) (bson.D, error) {
	if tenant.Get(ctx) == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	return mg.WithTenant(ctx, f), nil
}

// User returns the tenant's own set.
func (s *SetStorage) User(ctx context.Context) (*tasktier.UserRow, error) {
	f, err := tenantFilter(ctx, bson.D{})
	if err != nil {
		return nil, err
	}
	var row tasktier.UserRow
	err = s.users.FindOne(ctx, f).Decode(&row)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, tasktier.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find user tier set: %w", err)
	}
	return &row, nil
}

// CreateUserIfAbsent inserts set only when the tenant has none ($setOnInsert),
// then returns whichever row is stored: a racing first read gets the same set.
func (s *SetStorage) CreateUserIfAbsent(ctx context.Context, set tasktier.Set) (*tasktier.UserRow, error) {
	f, err := tenantFilter(ctx, bson.D{})
	if err != nil {
		return nil, err
	}
	update := bson.D{{Key: "$setOnInsert", Value: bson.D{
		{Key: "tenantID", Value: tenant.Get(ctx)}, {Key: "tiers", Value: set}, {Key: "updatedAt", Value: utc.Now()},
	}}}
	var row tasktier.UserRow
	err = s.users.FindOneAndUpdate(ctx, f, update, options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)).Decode(&row)
	if err != nil {
		return nil, fmt.Errorf("create user tier set: %w", err)
	}
	return &row, nil
}

// PutUser replaces the tenant's own set.
func (s *SetStorage) PutUser(ctx context.Context, set tasktier.Set) error {
	f, err := tenantFilter(ctx, bson.D{})
	if err != nil {
		return err
	}
	row := tasktier.UserRow{TenantID: tenant.Get(ctx), Tiers: set, UpdatedAt: utc.Now()}
	if _, err := s.users.ReplaceOne(ctx, f, row, options.Replace().SetUpsert(true)); err != nil {
		return fmt.Errorf("put user tier set: %w", err)
	}
	return nil
}

// Project returns the project's row.
func (s *SetStorage) Project(ctx context.Context, projectID bson.ObjectID) (*tasktier.ProjectRow, error) {
	f, err := tenantFilter(ctx, bson.D{{Key: "projectID", Value: projectID}})
	if err != nil {
		return nil, err
	}
	var row tasktier.ProjectRow
	err = s.projects.FindOne(ctx, f).Decode(&row)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, tasktier.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find project tier row: %w", err)
	}
	return &row, nil
}

// Projects returns the tier rows of the given projects in one query; a
// project without a row is missing from the map.
func (s *SetStorage) Projects(ctx context.Context, projectIDs []bson.ObjectID) (map[bson.ObjectID]*tasktier.ProjectRow, error) {
	out := map[bson.ObjectID]*tasktier.ProjectRow{}
	if len(projectIDs) == 0 {
		return out, nil
	}
	f, err := tenantFilter(ctx, bson.D{{Key: "projectID", Value: bson.D{{Key: "$in", Value: projectIDs}}}})
	if err != nil {
		return nil, err
	}
	cur, err := s.projects.Find(ctx, f)
	if err != nil {
		return nil, fmt.Errorf("find project tier rows: %w", err)
	}
	var rows []tasktier.ProjectRow
	if err := cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode project tier rows: %w", err)
	}
	for i := range rows {
		out[rows[i].ProjectID] = &rows[i]
	}
	return out, nil
}

// upsertProject applies a $set (and the identity fields) to the project's row.
func (s *SetStorage) upsertProject(ctx context.Context, projectID bson.ObjectID, set bson.D) error {
	f, err := tenantFilter(ctx, bson.D{{Key: "projectID", Value: projectID}})
	if err != nil {
		return err
	}
	set = append(set, bson.E{Key: "updatedAt", Value: utc.Now()})
	update := bson.D{{Key: "$set", Value: set}, {Key: "$setOnInsert", Value: bson.D{{Key: "tenantID", Value: tenant.Get(ctx)}, {Key: "projectID", Value: projectID}}}}
	if _, err := s.projects.UpdateOne(ctx, f, update, options.UpdateOne().SetUpsert(true)); err != nil {
		return fmt.Errorf("update project tier row: %w", err)
	}
	return nil
}

// PutProjectSet stores the project's own set.
func (s *SetStorage) PutProjectSet(ctx context.Context, projectID bson.ObjectID, set tasktier.Set) error {
	return s.upsertProject(ctx, projectID, bson.D{{Key: "tiers", Value: set}})
}

// ClearProjectSet removes the project's set, keeping its gates switch.
func (s *SetStorage) ClearProjectSet(ctx context.Context, projectID bson.ObjectID) error {
	f, err := tenantFilter(ctx, bson.D{{Key: "projectID", Value: projectID}})
	if err != nil {
		return err
	}
	if _, err := s.projects.UpdateOne(ctx, f, bson.D{{Key: "$unset", Value: bson.D{{Key: "tiers", Value: ""}}}}); err != nil {
		return fmt.Errorf("clear project tier set: %w", err)
	}
	return nil
}

// DeleteProject removes the project's row, the set and the switch with it.
func (s *SetStorage) DeleteProject(ctx context.Context, projectID bson.ObjectID) error {
	f, err := tenantFilter(ctx, bson.D{{Key: "projectID", Value: projectID}})
	if err != nil {
		return err
	}
	if _, err := s.projects.DeleteOne(ctx, f); err != nil {
		return fmt.Errorf("delete project tier row: %w", err)
	}
	return nil
}

// SetGates stores the project's tier gates switch.
func (s *SetStorage) SetGates(ctx context.Context, projectID bson.ObjectID, on bool) error {
	return s.upsertProject(ctx, projectID, bson.D{{Key: "gates", Value: on}})
}

// EnsureIndexes: one row per tenant and one per tenant and project.
func (s *SetStorage) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.users, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}}, Options: options.Index().SetUnique(true)},
	}); err != nil {
		return fmt.Errorf("task tier user indexes: %w", err)
	}
	if _, err := mg.EnsureIndexes(ctx, s.projects, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1}}, Options: options.Index().SetUnique(true)},
	}); err != nil {
		return fmt.Errorf("task tier project indexes: %w", err)
	}
	return nil
}
