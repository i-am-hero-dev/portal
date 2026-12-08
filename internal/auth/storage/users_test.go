package storage

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// testSession(t) is the package's database on the shared Mongo container; a
// test that calls it is skipped without Docker.
func testSession(t testing.TB) *mg.Session {
	t.Helper()
	return dockermongo.SharedSession(t, "test_auth")
}

// TestMain removes the shared Mongo container if a test started one
// (HERO-291: Mongo starts on first use, so unit tests run without Docker).
func TestMain(m *testing.M) {
	code := m.Run()
	dockermongo.StopShared()
	os.Exit(code)
}

func newTestStorage(t *testing.T) *MongoStorage {
	t.Helper()
	s := NewMongoStorage(testSession(t), zap.NewNop())
	require.NoError(t, s.EnsureIndexes(context.Background()))
	// Clean collection before each test
	_, err := s.coll.DeleteMany(context.Background(), map[string]any{})
	require.NoError(t, err)
	return s
}

func TestCreateAndFindByEmail(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	user := &model.User{
		Email:       "test@example.com",
		DisplayName: "Test User",
		Tier:        "free",
		AuthProviders: []model.AuthProvider{
			{Type: "github", ExternalID: "123", LinkedAt: utc.Now()},
		},
	}

	require.NoError(t, s.Create(ctx, user))
	assert.False(t, user.ID.IsZero())

	found, err := s.FindByEmail(ctx, "test@example.com")
	require.NoError(t, err)
	assert.Equal(t, "Test User", found.DisplayName)
	assert.Equal(t, "free", found.Tier)
}

func TestFindByProvider(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	user := &model.User{
		Email: "provider@example.com",
		Tier:  "free",
		AuthProviders: []model.AuthProvider{
			{Type: "github", ExternalID: "456", LinkedAt: utc.Now()},
		},
	}
	require.NoError(t, s.Create(ctx, user))

	found, err := s.FindByProvider(ctx, "github", "456")
	require.NoError(t, err)
	assert.Equal(t, "provider@example.com", found.Email)
}

func TestFindByProviderNotFound(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	_, err := s.FindByProvider(ctx, "github", "nonexistent")
	require.Error(t, err)
	var domainErr *errx.Error
	require.ErrorAs(t, err, &domainErr)
	assert.Equal(t, errx.KindNotFound, domainErr.Kind())
}

func TestAddProvider(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	user := &model.User{
		Email: "multi@example.com",
		Tier:  "free",
		AuthProviders: []model.AuthProvider{
			{Type: "github", ExternalID: "789", LinkedAt: utc.Now()},
		},
	}
	require.NoError(t, s.Create(ctx, user))

	newProvider := model.AuthProvider{
		Type:       "google",
		ExternalID: "g-123",
		LinkedAt:   utc.Now(),
	}
	require.NoError(t, s.AddProvider(ctx, user.IDHex(), newProvider))

	found, err := s.FindByEmail(ctx, "multi@example.com")
	require.NoError(t, err)
	assert.Len(t, found.AuthProviders, 2)
}

func TestCreateDuplicateEmail(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	user1 := &model.User{Email: "dup@example.com", Tier: "free"}
	require.NoError(t, s.Create(ctx, user1))

	user2 := &model.User{Email: "dup@example.com", Tier: "free"}
	err := s.Create(ctx, user2)
	require.Error(t, err)
	var domainErr *errx.Error
	require.ErrorAs(t, err, &domainErr)
	assert.Equal(t, errx.KindConflict, domainErr.Kind())
}

func TestFindByID(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	user := &model.User{Email: "findid@example.com", Tier: "free"}
	require.NoError(t, s.Create(ctx, user))

	found, err := s.FindByID(ctx, user.IDHex())
	require.NoError(t, err)
	assert.Equal(t, "findid@example.com", found.Email)
}

func TestUpdate(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	user := &model.User{Email: "update@example.com", Tier: "free", DisplayName: "Old"}
	require.NoError(t, s.Create(ctx, user))

	user.DisplayName = "New"
	require.NoError(t, s.Update(ctx, user))

	found, err := s.FindByEmail(ctx, "update@example.com")
	require.NoError(t, err)
	assert.Equal(t, "New", found.DisplayName)
}

func TestUpdate_NotFound(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	user := &model.User{
		ID:    bson.NewObjectID(),
		Email: "ghost@example.com",
		Tier:  "free",
	}
	err := s.Update(ctx, user)
	require.Error(t, err)
	var domainErr *errx.Error
	require.ErrorAs(t, err, &domainErr)
	assert.Equal(t, errx.KindNotFound, domainErr.Kind())
}

func TestFindByEmail_NotFound(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	_, err := s.FindByEmail(ctx, "nonexistent@example.com")
	require.Error(t, err)
	var domainErr *errx.Error
	require.ErrorAs(t, err, &domainErr)
	assert.Equal(t, errx.KindNotFound, domainErr.Kind())
}

func TestFindByID_InvalidID(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	_, err := s.FindByID(ctx, "not-a-valid-oid")
	require.Error(t, err)
	var domainErr *errx.Error
	require.ErrorAs(t, err, &domainErr)
	assert.Equal(t, errx.KindValidation, domainErr.Kind())
}

func TestFindByID_NotFound(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	_, err := s.FindByID(ctx, bson.NewObjectID().Hex())
	require.Error(t, err)
	var domainErr *errx.Error
	require.ErrorAs(t, err, &domainErr)
	assert.Equal(t, errx.KindNotFound, domainErr.Kind())
}

func TestFindByIDWithTenant_InvalidID(t *testing.T) {
	s := newTestStorage(t)
	ctx := tenant.Set(context.Background(), "some-tenant")

	_, err := s.FindByIDWithTenant(ctx, "bad-id")
	require.Error(t, err)
	var domainErr *errx.Error
	require.ErrorAs(t, err, &domainErr)
	assert.Equal(t, errx.KindValidation, domainErr.Kind())
}

func TestFindByIDWithTenant_NotFound(t *testing.T) {
	s := newTestStorage(t)
	ctx := tenant.Set(context.Background(), "some-tenant")

	_, err := s.FindByIDWithTenant(ctx, bson.NewObjectID().Hex())
	require.Error(t, err)
	var domainErr *errx.Error
	require.ErrorAs(t, err, &domainErr)
	assert.Equal(t, errx.KindNotFound, domainErr.Kind())
}

// TestAddProvider_NullProviders verifies linking a provider to a user whose
// authProviders field is stored as null (users created without a provider,
// e.g. via magic link) — a plain $push fails on such documents.
func TestAddProvider_NullProviders(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	user := &model.User{Email: "nullprov@example.com", Tier: "free"}
	require.NoError(t, s.Create(ctx, user))
	_, err := s.coll.UpdateByID(ctx, user.ID, bson.D{{Key: "$set", Value: bson.D{{Key: "authProviders", Value: nil}}}})
	require.NoError(t, err)

	p := model.AuthProvider{Type: "google", ExternalID: "g-null", LinkedAt: utc.Now()}
	require.NoError(t, s.AddProvider(ctx, user.IDHex(), p))

	found, err := s.FindByEmail(ctx, "nullprov@example.com")
	require.NoError(t, err)
	require.Len(t, found.AuthProviders, 1)
	assert.Equal(t, "g-null", found.AuthProviders[0].ExternalID)
}

func TestAddProvider_InvalidID(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	err := s.AddProvider(ctx, "bad-id", model.AuthProvider{Type: "github", ExternalID: "x"})
	require.Error(t, err)
	var domainErr *errx.Error
	require.ErrorAs(t, err, &domainErr)
	assert.Equal(t, errx.KindValidation, domainErr.Kind())
}

func TestAddProvider_NotFound(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	err := s.AddProvider(ctx, bson.NewObjectID().Hex(), model.AuthProvider{Type: "github", ExternalID: "x"})
	require.Error(t, err)
	var domainErr *errx.Error
	require.ErrorAs(t, err, &domainErr)
	assert.Equal(t, errx.KindNotFound, domainErr.Kind())
}

func TestSetTenantID(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	user := &model.User{Email: "settenant@example.com", Tier: "free"}
	require.NoError(t, s.Create(ctx, user))
	assert.Empty(t, user.TenantID)

	require.NoError(t, s.SetTenantID(ctx, user.ID, "new-tenant-id"))

	found, err := s.FindByID(ctx, user.IDHex())
	require.NoError(t, err)
	assert.Equal(t, "new-tenant-id", found.TenantID)
}

func TestSetTenantID_NotFound(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	err := s.SetTenantID(ctx, bson.NewObjectID(), "some-tenant")
	require.Error(t, err)
	var domainErr *errx.Error
	require.ErrorAs(t, err, &domainErr)
	assert.Equal(t, errx.KindNotFound, domainErr.Kind())
}

func TestUserStorage_UpdateProfile(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	// Create user with tenant
	user := &model.User{Email: "profile@example.com", Tier: "free", DisplayName: "Old Name"}
	require.NoError(t, s.Create(ctx, user))
	require.NoError(t, s.SetTenantID(ctx, user.ID, user.IDHex()))

	ctx = tenant.Set(ctx, user.IDHex())

	// Update display name only
	newName := "New Name"
	require.NoError(t, s.UpdateProfile(ctx, user.IDHex(), model.ProfileUpdate{DisplayName: &newName}))

	found, err := s.FindByID(ctx, user.IDHex())
	require.NoError(t, err)
	assert.Equal(t, "New Name", found.DisplayName)

	// Update bio and preferences
	bio := "My bio"
	prefs := model.Preferences{EmailNotifications: true, DigestFrequency: "weekly"}
	require.NoError(t, s.UpdateProfile(ctx, user.IDHex(), model.ProfileUpdate{Bio: &bio, Preferences: &prefs}))

	found, err = s.FindByID(ctx, user.IDHex())
	require.NoError(t, err)
	assert.Equal(t, "My bio", found.Bio)
	assert.True(t, found.Preferences.EmailNotifications)
	assert.Equal(t, "weekly", found.Preferences.DigestFrequency)
	assert.False(t, found.UpdatedAt.Before(user.UpdatedAt.Truncate(time.Millisecond)), "updatedAt moves forward (MongoDB keeps milliseconds)")
}

func TestUserStorage_UpdateProfile_TenantIsolation(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	// Create user with tenant A
	user := &model.User{Email: "tenantA@example.com", Tier: "free"}
	require.NoError(t, s.Create(ctx, user))
	require.NoError(t, s.SetTenantID(ctx, user.ID, "tenant-a"))

	// Try updating with wrong tenant context
	ctx = tenant.Set(ctx, "tenant-b")
	name := "Hacked"
	err := s.UpdateProfile(ctx, user.IDHex(), model.ProfileUpdate{DisplayName: &name})
	require.Error(t, err)
	var domainErr *errx.Error
	require.ErrorAs(t, err, &domainErr)
	assert.Equal(t, errx.KindNotFound, domainErr.Kind())
}

func TestUserStorage_UpdateProfile_InvalidID(t *testing.T) {
	s := newTestStorage(t)
	ctx := tenant.Set(context.Background(), "some-tenant")

	name := "Test"
	err := s.UpdateProfile(ctx, "bad-id", model.ProfileUpdate{DisplayName: &name})
	require.Error(t, err)
	var domainErr *errx.Error
	require.ErrorAs(t, err, &domainErr)
	assert.Equal(t, errx.KindValidation, domainErr.Kind())
}

func TestSetTimeFn(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()

	fixedTime := utc.Now().Add(-24 * time.Hour)
	s.SetTimeFn(func() time.Time { return fixedTime })

	user := &model.User{Email: "timefn@example.com", Tier: "free"}
	require.NoError(t, s.Create(ctx, user))

	assert.Equal(t, fixedTime.Unix(), user.CreatedAt.Unix())
	assert.Equal(t, fixedTime.Unix(), user.UpdatedAt.Unix())
}

func TestUserStorage_UpdateProfile_ThemeSurvivesPreferencesForm(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()
	user := &model.User{Email: "theme@example.com", Tier: "free"}
	require.NoError(t, s.Create(ctx, user))
	require.NoError(t, s.SetTenantID(ctx, user.ID, user.IDHex()))
	ctx = tenant.Set(ctx, user.IDHex())

	dark := model.ThemeDark
	require.NoError(t, s.UpdateProfile(ctx, user.IDHex(), model.ProfileUpdate{Theme: &dark}))
	// The profile form sends preferences without a theme.
	prefs := model.Preferences{EmailNotifications: true, DigestFrequency: "daily"}
	require.NoError(t, s.UpdateProfile(ctx, user.IDHex(), model.ProfileUpdate{Preferences: &prefs}))

	found, err := s.FindByID(ctx, user.IDHex())
	require.NoError(t, err)
	assert.Equal(t, model.ThemeDark, found.Preferences.Theme)
	assert.Equal(t, "daily", found.Preferences.DigestFrequency)
}

// TestFindByEmail_IgnoresCase: a row stored with mixed case (created before
// sign-in normalised addresses) is still found by the lowercase address, so
// the same mailbox can never become a second account.
func TestFindByEmail_IgnoresCase(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()
	require.NoError(t, s.Create(ctx, &model.User{Email: "Legacy@Example.com", Tier: "free"}))

	found, err := s.FindByEmail(ctx, "legacy@example.com")
	require.NoError(t, err)
	assert.Equal(t, "Legacy@Example.com", found.Email)
}
