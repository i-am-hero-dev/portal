// Package storage provides MongoDB-backed user persistence.
package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

const collectionName = "users"

// MongoStorage implements UserStorage using MongoDB.
type MongoStorage struct {
	coll   *mongo.Collection
	log    *zap.Logger
	timeFn func() time.Time
}

// NewMongoStorage creates a new MongoStorage.
func NewMongoStorage(session *mg.Session, log *zap.Logger) *MongoStorage {
	return &MongoStorage{
		coll:   session.Collection(collectionName),
		log:    log,
		timeFn: utc.DefaultTimeFn(),
	}
}

// SetTimeFn sets the time function for testing.
func (s *MongoStorage) SetTimeFn(timeFn func() time.Time) {
	s.timeFn = timeFn
}

// EnsureIndexes creates the required indexes on the users collection.
func (s *MongoStorage) EnsureIndexes(ctx context.Context) error {
	indexes := []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "email", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		{
			Keys: bson.D{
				{Key: "authProviders.type", Value: 1},
				{Key: "authProviders.externalID", Value: 1},
			},
			Options: options.Index().SetUnique(true).SetSparse(true),
		},
	}

	_, err := mg.EnsureIndexes(ctx, s.coll, indexes)
	if err != nil {
		return fmt.Errorf("ensure user indexes: %w", err)
	}
	return nil
}

// FindByEmail finds a user by email address, ignoring case. New users are
// stored lowercase (the service normalises), but rows created before that may
// be mixed-case; a case-insensitive collation matches both without a
// migration. It scans instead of using the unique index, which is fine for the
// size of this table and only runs at sign-in.
func (s *MongoStorage) FindByEmail(ctx context.Context, email string) (*model.User, error) {
	var user model.User
	opts := options.FindOne().SetCollation(&options.Collation{Locale: "en", Strength: 2})
	err := s.coll.FindOne(ctx, bson.D{{Key: "email", Value: email}}, opts).Decode(&user)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errx.NotFound("user not found")
	}
	if err != nil {
		return nil, fmt.Errorf("find user by email: %w", err)
	}
	return &user, nil
}

// FindByProvider finds a user by provider type and external ID.
func (s *MongoStorage) FindByProvider(ctx context.Context, providerType, externalID string) (*model.User, error) {
	var user model.User
	filter := bson.D{
		{Key: "authProviders.type", Value: providerType},
		{Key: "authProviders.externalID", Value: externalID},
	}
	err := s.coll.FindOne(ctx, filter).Decode(&user)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errx.NotFound("user not found")
	}
	if err != nil {
		return nil, fmt.Errorf("find user by provider: %w", err)
	}
	return &user, nil
}

// FindByID finds a user by ID.
func (s *MongoStorage) FindByID(ctx context.Context, id string) (*model.User, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, errx.Validation("invalid user ID")
	}
	var user model.User
	err = s.coll.FindOne(ctx, bson.D{{Key: "_id", Value: oid}}).Decode(&user)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errx.NotFound("user not found")
	}
	if err != nil {
		return nil, fmt.Errorf("find user by id: %w", err)
	}
	return &user, nil
}

// FindByIDWithTenant finds a user by ID with tenant isolation.
// Use in authenticated paths where tenant context is guaranteed.
func (s *MongoStorage) FindByIDWithTenant(ctx context.Context, id string) (*model.User, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, errx.Validation("invalid user ID")
	}
	filter, err := ownRecord(ctx, oid, id)
	if err != nil {
		return nil, err
	}
	var user model.User
	err = s.coll.FindOne(ctx, filter).Decode(&user)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errx.NotFound("user not found")
	}
	if err != nil {
		return nil, fmt.Errorf("find user by id with tenant: %w", err)
	}
	return &user, nil
}

// Create inserts a new user.
func (s *MongoStorage) Create(ctx context.Context, user *model.User) error {
	now := s.timeFn()
	user.CreatedAt = now
	user.UpdatedAt = now

	result, err := s.coll.InsertOne(ctx, user)
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return errx.Conflict("user with this email or provider already exists")
		}
		return fmt.Errorf("create user: %w", err)
	}

	if oid, ok := result.InsertedID.(bson.ObjectID); ok {
		user.ID = oid
	}
	return nil
}

// SetTenantID sets the tenantID for a user in a single targeted update.
func (s *MongoStorage) SetTenantID(ctx context.Context, userID bson.ObjectID, tenantID string) error {
	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "tenantID", Value: tenantID},
			{Key: "updatedAt", Value: s.timeFn()},
		}},
	}
	result, err := s.coll.UpdateByID(ctx, userID, update)
	if err != nil {
		return fmt.Errorf("set tenant id: %w", err)
	}
	if result.MatchedCount == 0 {
		return errx.NotFound("user not found")
	}
	return nil
}

// UpdateProfile performs a partial update of user profile fields with tenant isolation.
// Only non-nil fields in the update are applied via $set.
func (s *MongoStorage) UpdateProfile(ctx context.Context, id string, update model.ProfileUpdate) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return errx.Validation("invalid user ID")
	}

	setFields := bson.D{{Key: "updatedAt", Value: s.timeFn()}}
	if update.DisplayName != nil {
		setFields = append(setFields, bson.E{Key: "displayName", Value: *update.DisplayName})
	}
	if update.Bio != nil {
		setFields = append(setFields, bson.E{Key: "bio", Value: *update.Bio})
	}
	if update.AvatarURL != nil {
		setFields = append(setFields, bson.E{Key: "avatarURL", Value: *update.AvatarURL})
	}
	// Preferences are set field by field so the profile form (which knows
	// nothing about the theme) does not wipe preferences.theme.
	if update.Preferences != nil {
		setFields = append(setFields,
			bson.E{Key: "preferences.emailNotifications", Value: update.Preferences.EmailNotifications},
			bson.E{Key: "preferences.digestFrequency", Value: update.Preferences.DigestFrequency})
	}
	if update.Theme != nil {
		setFields = append(setFields, bson.E{Key: "preferences.theme", Value: *update.Theme})
	}
	if update.FocusArea != nil {
		setFields = append(setFields, bson.E{Key: "preferences.focusArea", Value: *update.FocusArea})
	}

	filter, err := ownRecord(ctx, oid, id)
	if err != nil {
		return err
	}
	result, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: setFields}})
	if err != nil {
		return fmt.Errorf("update profile: %w", err)
	}
	if result.MatchedCount == 0 {
		return errx.NotFound("user not found")
	}
	return nil
}

// Update updates an existing user.
func (s *MongoStorage) Update(ctx context.Context, user *model.User) error {
	user.UpdatedAt = s.timeFn()

	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "email", Value: user.Email},
			{Key: "displayName", Value: user.DisplayName},
			{Key: "avatarURL", Value: user.AvatarURL},
			{Key: "tier", Value: user.Tier},
			{Key: "tenantID", Value: user.TenantID},
			{Key: "authProviders", Value: user.AuthProviders},
			{Key: "updatedAt", Value: user.UpdatedAt},
			{Key: "deletedAt", Value: user.DeletedAt},
		}},
	}

	result, err := s.coll.UpdateByID(ctx, user.ID, update)
	if err != nil {
		return fmt.Errorf("update user: %w", err)
	}
	if result.MatchedCount == 0 {
		return errx.NotFound("user not found")
	}
	return nil
}
