package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/audit"
	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/internal/auth/provider"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// --- Mock storage ---

type mockStorage struct {
	mock.Mock
}

func (m *mockStorage) FindByEmail(ctx context.Context, email string) (*model.User, error) {
	args := m.Called(ctx, email)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*model.User), args.Error(1)
}

func (m *mockStorage) FindByProvider(ctx context.Context, providerType, externalID string) (*model.User, error) {
	args := m.Called(ctx, providerType, externalID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*model.User), args.Error(1)
}

func (m *mockStorage) FindByID(ctx context.Context, id string) (*model.User, error) {
	args := m.Called(ctx, id)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*model.User), args.Error(1)
}

func (m *mockStorage) FindByIDWithTenant(ctx context.Context, id string) (*model.User, error) {
	args := m.Called(ctx, id)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*model.User), args.Error(1)
}

func (m *mockStorage) Create(ctx context.Context, user *model.User) error {
	args := m.Called(ctx, user)
	// Simulate ID generation
	if user.ID.IsZero() {
		user.ID = bson.NewObjectID()
	}
	return args.Error(0)
}

func (m *mockStorage) AddProvider(ctx context.Context, userID string, p model.AuthProvider) error {
	args := m.Called(ctx, userID, p)
	return args.Error(0)
}

func (m *mockStorage) SetTenantID(ctx context.Context, userID bson.ObjectID, tenantID string) error {
	args := m.Called(ctx, userID, tenantID)
	return args.Error(0)
}

func (m *mockStorage) Update(ctx context.Context, user *model.User) error {
	args := m.Called(ctx, user)
	return args.Error(0)
}

func (m *mockStorage) UpdateProfile(ctx context.Context, id string, update model.ProfileUpdate) error {
	args := m.Called(ctx, id, update)
	return args.Error(0)
}

func (m *mockStorage) UpdateLastSeen(_ context.Context, _ string, _ time.Time) error {
	return nil
}

// --- Mock provider ---

type mockProvider struct {
	name string
	info *auth.ProviderUserInfo
	tp   *auth.ProviderTokenPair
	err  error
}

func (m *mockProvider) Name() string            { return m.name }
func (m *mockProvider) AuthURL(_ string) string { return "https://example.com/auth" }
func (m *mockProvider) Exchange(_ context.Context, _ string) (*auth.ProviderUserInfo, *auth.ProviderTokenPair, error) {
	return m.info, m.tp, m.err
}

func newTestService(t *testing.T, store *mockStorage, _ *mockProvider) *Service {
	t.Helper()
	// Use a minimal Redis client — tests that need Redis will set up real one
	rdb := redis.NewClient(&redis.Options{Addr: "localhost:6389"})
	reg := &provider.Registry{}
	_ = reg // We'll bypass registry for direct tests

	svc := &Service{
		storage:  store,
		keys:     testKeys(t),
		log:      zap.NewNop(),
		rdb:      rdb,
		timeFn:   utc.DefaultTimeFn(),
		auditSvc: audit.NewNoOpService(),
	}
	return svc
}

func TestHandleOAuthCallback_NewUser(t *testing.T) {
	store := new(mockStorage)
	mp := &mockProvider{
		name: "github",
		info: &auth.ProviderUserInfo{
			ExternalID:    "123",
			Email:         "test@example.com",
			EmailVerified: true,
			DisplayName:   "Test User",
			AvatarURL:     "https://avatar.url",
		},
		tp: &auth.ProviderTokenPair{
			AccessToken:  "access",
			RefreshToken: "refresh",
		},
	}

	svc := newTestService(t, store, mp)
	// Set up a manual registry with our mock
	svc.registry = newMockRegistry(mp)

	ctx := context.Background()

	// Provider lookup returns not found
	store.On("FindByProvider", ctx, "github", "123").Return(nil, errx.NotFound("not found"))
	// Email lookup returns not found
	store.On("FindByEmail", ctx, "test@example.com").Return(nil, errx.NotFound("not found"))
	// Create succeeds
	store.On("Create", ctx, mock.AnythingOfType("*model.User")).Return(nil)
	// SetTenantID to set tenantID = userID
	store.On("SetTenantID", ctx, mock.AnythingOfType("bson.ObjectID"), mock.AnythingOfType("string")).Return(nil)

	user, err := svc.HandleOAuthCallback(ctx, "github", "code123", "state123")
	require.NoError(t, err)
	assert.Equal(t, "test@example.com", user.Email)
	assert.Equal(t, "free", user.Tier)
	assert.Len(t, user.AuthProviders, 1)
	assert.Equal(t, "github", user.AuthProviders[0].Type)
	// Tokens should be encrypted (not plaintext)
	assert.NotEqual(t, "access", user.AuthProviders[0].AccessToken)
	store.AssertExpectations(t)
}

func TestHandleOAuthCallback_ExistingUserByProvider(t *testing.T) {
	store := new(mockStorage)
	existingUser := &model.User{
		ID:    bson.NewObjectID(),
		Email: "existing@example.com",
		Tier:  "free",
		AuthProviders: []model.AuthProvider{
			{Type: "github", ExternalID: "123"},
		},
	}

	mp := &mockProvider{
		name: "github",
		info: &auth.ProviderUserInfo{ExternalID: "123", Email: "existing@example.com", EmailVerified: true},
		tp:   &auth.ProviderTokenPair{AccessToken: "a", RefreshToken: "r"},
	}

	svc := newTestService(t, store, mp)
	svc.registry = newMockRegistry(mp)
	ctx := context.Background()

	store.On("FindByProvider", ctx, "github", "123").Return(existingUser, nil)

	user, err := svc.HandleOAuthCallback(ctx, "github", "code", "state")
	require.NoError(t, err)
	assert.Equal(t, "existing@example.com", user.Email)
	store.AssertExpectations(t)
}

func TestHandleOAuthCallback_LinkByEmail(t *testing.T) {
	store := new(mockStorage)
	existingUser := &model.User{
		ID:    bson.NewObjectID(),
		Email: "shared@example.com",
		Tier:  "free",
		AuthProviders: []model.AuthProvider{
			{Type: "github", ExternalID: "gh-1"},
		},
	}

	mp := &mockProvider{
		name: "google",
		info: &auth.ProviderUserInfo{ExternalID: "g-1", Email: "shared@example.com", EmailVerified: true},
		tp:   &auth.ProviderTokenPair{AccessToken: "a", RefreshToken: "r"},
	}

	svc := newTestService(t, store, mp)
	svc.registry = newMockRegistry(mp)
	ctx := context.Background()

	store.On("FindByProvider", ctx, "google", "g-1").Return(nil, errx.NotFound("not found"))
	store.On("FindByEmail", ctx, "shared@example.com").Return(existingUser, nil)
	store.On("AddProvider", ctx, existingUser.IDHex(), mock.AnythingOfType("model.AuthProvider")).Return(nil)

	user, err := svc.HandleOAuthCallback(ctx, "google", "code", "state")
	require.NoError(t, err)
	assert.Equal(t, "shared@example.com", user.Email)
	store.AssertExpectations(t)
}

func TestGetCurrentUser(t *testing.T) {
	store := new(mockStorage)
	oid := bson.NewObjectID()
	expectedUser := &model.User{ID: oid, Email: "user@test.com"}

	store.On("FindByID", mock.Anything, oid.Hex()).Return(expectedUser, nil)

	svc := newTestService(t, store, nil)
	user, err := svc.GetCurrentUser(context.Background(), oid.Hex())
	require.NoError(t, err)
	assert.Equal(t, "user@test.com", user.Email)
}

// --- Helper to create a mock registry ---

func newMockRegistry(mp *mockProvider) *provider.Registry {
	// We create a registry and inject our mock using the exported interface
	// Since Registry uses a map internally, we use a wrapper approach
	return provider.NewMockRegistry(mp.Name(), mp)
}

// TestHandleOAuthCallback_UnknownProvider verifies that HandleOAuthCallback returns
// a validation error when the requested provider is not registered. This guards against
// callers supplying arbitrary provider names that have no backing implementation.
func TestHandleOAuthCallback_UnknownProvider(t *testing.T) {
	store := new(mockStorage)
	// Register a different provider so "github" is not found.
	otherMp := &mockProvider{name: "google"}
	svc := newTestService(t, store, nil)
	svc.registry = newMockRegistry(otherMp)

	_, err := svc.HandleOAuthCallback(context.Background(), "github", "code", "state")
	require.Error(t, err)

	// The error must be a domain validation error, not a generic one.
	var domainErr *errx.Error
	require.True(t, errors.As(err, &domainErr), "expected errx.Error, got: %T", err)
	assert.Equal(t, errx.KindValidation, domainErr.Kind())
}

// TestHandleOAuthCallback_ProviderExchangeError verifies that a failure in the OAuth
// token exchange is propagated back to the caller. This covers network errors or invalid
// authorization codes returned by the upstream OAuth provider.
func TestHandleOAuthCallback_ProviderExchangeError(t *testing.T) {
	store := new(mockStorage)
	exchangeErr := fmt.Errorf("upstream OAuth error: token expired")
	mp := &mockProvider{
		name: "github",
		err:  exchangeErr,
	}
	svc := newTestService(t, store, mp)
	svc.registry = newMockRegistry(mp)

	_, err := svc.HandleOAuthCallback(context.Background(), "github", "code", "state")
	require.Error(t, err)
	assert.ErrorContains(t, err, "upstream OAuth error: token expired")
}

// TestHandleOAuthCallback_FindByProviderNonNotFoundError verifies that a non-NotFound
// storage error during provider lookup (e.g. a DB connection failure) is returned
// immediately without attempting email-based account linking.
func TestHandleOAuthCallback_FindByProviderNonNotFoundError(t *testing.T) {
	store := new(mockStorage)
	mp := &mockProvider{
		name: "github",
		info: &auth.ProviderUserInfo{ExternalID: "123", Email: "test@example.com", EmailVerified: true},
		tp:   &auth.ProviderTokenPair{AccessToken: "a", RefreshToken: "r"},
	}
	svc := newTestService(t, store, mp)
	svc.registry = newMockRegistry(mp)
	ctx := context.Background()

	// Return a plain infrastructure error — not an errx.NotFound — so the service
	// must treat it as fatal and not fall through to email linking.
	dbErr := fmt.Errorf("db connection lost")
	store.On("FindByProvider", ctx, "github", "123").Return(nil, dbErr)

	_, err := svc.HandleOAuthCallback(ctx, "github", "code", "state")
	require.Error(t, err)
	assert.ErrorIs(t, err, dbErr)
	// FindByEmail must never be called when FindByProvider fails with a non-NotFound error.
	store.AssertNotCalled(t, "FindByEmail", mock.Anything, mock.Anything)
}

// TestHandleOAuthCallback_FindByEmailNonNotFoundError verifies that a non-NotFound
// error returned from FindByEmail during the email-linking step is surfaced to the
// caller rather than silently creating a duplicate account.
func TestHandleOAuthCallback_FindByEmailNonNotFoundError(t *testing.T) {
	store := new(mockStorage)
	mp := &mockProvider{
		name: "github",
		info: &auth.ProviderUserInfo{ExternalID: "456", Email: "clash@example.com", EmailVerified: true},
		tp:   &auth.ProviderTokenPair{AccessToken: "a", RefreshToken: "r"},
	}
	svc := newTestService(t, store, mp)
	svc.registry = newMockRegistry(mp)
	ctx := context.Background()

	// Provider not found — proceed to email lookup.
	store.On("FindByProvider", ctx, "github", "456").Return(nil, errx.NotFound("not found"))
	// Email lookup fails with a non-NotFound DB error.
	dbErr := fmt.Errorf("replica set election in progress")
	store.On("FindByEmail", ctx, "clash@example.com").Return(nil, dbErr)

	_, err := svc.HandleOAuthCallback(ctx, "github", "code", "state")
	require.Error(t, err)
	assert.ErrorIs(t, err, dbErr)
	store.AssertExpectations(t)
}

// TestLinkProvider_UnknownProvider verifies that LinkProvider rejects provider names
// that are not registered, returning a validation error before performing any I/O.
func TestLinkProvider_UnknownProvider(t *testing.T) {
	store := new(mockStorage)
	otherMp := &mockProvider{name: "google"}
	svc := newTestService(t, store, nil)
	svc.registry = newMockRegistry(otherMp)

	err := svc.LinkProvider(context.Background(), "user-id-123", "github", "code")
	require.Error(t, err)

	var domainErr *errx.Error
	require.True(t, errors.As(err, &domainErr), "expected errx.Error, got: %T", err)
	assert.Equal(t, errx.KindValidation, domainErr.Kind())
}

// TestLinkProvider_ExchangeError verifies that a failure during the OAuth token
// exchange in LinkProvider is propagated to the caller without touching storage.
func TestLinkProvider_ExchangeError(t *testing.T) {
	store := new(mockStorage)
	exchangeErr := fmt.Errorf("exchange failed: invalid grant")
	mp := &mockProvider{
		name: "github",
		err:  exchangeErr,
	}
	svc := newTestService(t, store, mp)
	svc.registry = newMockRegistry(mp)

	err := svc.LinkProvider(context.Background(), "user-id-123", "github", "code")
	require.Error(t, err)
	assert.ErrorContains(t, err, "exchange failed: invalid grant")
	store.AssertNotCalled(t, "AddProvider", mock.Anything, mock.Anything, mock.Anything)
}

// TestLinkProvider_AddProviderError verifies that a storage failure in AddProvider
// (e.g. duplicate provider already linked) is returned to the caller.
func TestLinkProvider_AddProviderError(t *testing.T) {
	store := new(mockStorage)
	mp := &mockProvider{
		name: "github",
		info: &auth.ProviderUserInfo{ExternalID: "789", Email: "link@example.com", EmailVerified: true},
		tp:   &auth.ProviderTokenPair{AccessToken: "tok", RefreshToken: "ref"},
	}
	svc := newTestService(t, store, mp)
	svc.registry = newMockRegistry(mp)
	ctx := context.Background()

	storageErr := fmt.Errorf("provider already linked")
	store.On("AddProvider", ctx, "user-id-456", mock.AnythingOfType("model.AuthProvider")).
		Return(storageErr)

	err := svc.LinkProvider(ctx, "user-id-456", "github", "code")
	require.Error(t, err)
	assert.ErrorIs(t, err, storageErr)
	store.AssertExpectations(t)
}

func TestFindOrCreateUserByEmail_ExistingUser(t *testing.T) {
	store := new(mockStorage)
	svc := newTestService(t, store, nil)
	ctx := context.Background()

	existing := &model.User{ID: bson.NewObjectID(), Email: "exists@example.com"}
	store.On("FindByEmail", ctx, "exists@example.com").Return(existing, nil)

	user, err := svc.findOrCreateUserByEmail(ctx, "exists@example.com")
	require.NoError(t, err)
	assert.Equal(t, "exists@example.com", user.Email)
}

func TestFindOrCreateUserByEmail_NonNotFoundError(t *testing.T) {
	store := new(mockStorage)
	svc := newTestService(t, store, nil)
	ctx := context.Background()

	dbErr := fmt.Errorf("connection refused")
	store.On("FindByEmail", ctx, "err@example.com").Return(nil, dbErr)

	_, err := svc.findOrCreateUserByEmail(ctx, "err@example.com")
	require.ErrorIs(t, err, dbErr)
}

func TestFindOrCreateUserByEmail_CreatesNewUser(t *testing.T) {
	store := new(mockStorage)
	svc := newTestService(t, store, nil)
	ctx := context.Background()

	store.On("FindByEmail", ctx, "new@example.com").Return(nil, errx.NotFound("not found"))
	store.On("Create", ctx, mock.AnythingOfType("*model.User")).Return(nil)
	store.On("SetTenantID", ctx, mock.AnythingOfType("bson.ObjectID"), mock.AnythingOfType("string")).Return(nil)

	user, err := svc.findOrCreateUserByEmail(ctx, "new@example.com")
	require.NoError(t, err)
	assert.Equal(t, "new@example.com", user.Email)
	assert.Equal(t, "free", user.Tier)
	store.AssertExpectations(t)
}

func TestFindOrCreateUserByEmail_CreateError(t *testing.T) {
	store := new(mockStorage)
	svc := newTestService(t, store, nil)
	ctx := context.Background()

	store.On("FindByEmail", ctx, "fail@example.com").Return(nil, errx.NotFound("not found"))
	createErr := fmt.Errorf("write concern error")
	store.On("Create", ctx, mock.AnythingOfType("*model.User")).Return(createErr)

	_, err := svc.findOrCreateUserByEmail(ctx, "fail@example.com")
	require.ErrorIs(t, err, createErr)
}

func TestFindOrCreateUserByEmail_SetTenantIDError(t *testing.T) {
	store := new(mockStorage)
	svc := newTestService(t, store, nil)
	ctx := context.Background()

	store.On("FindByEmail", ctx, "tid@example.com").Return(nil, errx.NotFound("not found"))
	store.On("Create", ctx, mock.AnythingOfType("*model.User")).Return(nil)
	tidErr := fmt.Errorf("set tenant failed")
	store.On("SetTenantID", ctx, mock.AnythingOfType("bson.ObjectID"), mock.AnythingOfType("string")).Return(tidErr)

	_, err := svc.findOrCreateUserByEmail(ctx, "tid@example.com")
	require.ErrorIs(t, err, tidErr)
}

func TestHandleOAuthCallback_NewUser_CreateError(t *testing.T) {
	store := new(mockStorage)
	mp := &mockProvider{
		name: "github",
		info: &auth.ProviderUserInfo{ExternalID: "c1", Email: "create-err@example.com", EmailVerified: true},
		tp:   &auth.ProviderTokenPair{AccessToken: "a", RefreshToken: "r"},
	}
	svc := newTestService(t, store, mp)
	svc.registry = newMockRegistry(mp)
	ctx := context.Background()

	store.On("FindByProvider", ctx, "github", "c1").Return(nil, errx.NotFound("not found"))
	store.On("FindByEmail", ctx, "create-err@example.com").Return(nil, errx.NotFound("not found"))
	createErr := fmt.Errorf("write failed")
	store.On("Create", ctx, mock.AnythingOfType("*model.User")).Return(createErr)

	_, err := svc.HandleOAuthCallback(ctx, "github", "code", "state")
	require.ErrorIs(t, err, createErr)
}

func TestHandleOAuthCallback_NewUser_SetTenantIDError(t *testing.T) {
	store := new(mockStorage)
	mp := &mockProvider{
		name: "github",
		info: &auth.ProviderUserInfo{ExternalID: "s1", Email: "settid-err@example.com", EmailVerified: true},
		tp:   &auth.ProviderTokenPair{AccessToken: "a", RefreshToken: "r"},
	}
	svc := newTestService(t, store, mp)
	svc.registry = newMockRegistry(mp)
	ctx := context.Background()

	store.On("FindByProvider", ctx, "github", "s1").Return(nil, errx.NotFound("not found"))
	store.On("FindByEmail", ctx, "settid-err@example.com").Return(nil, errx.NotFound("not found"))
	store.On("Create", ctx, mock.AnythingOfType("*model.User")).Return(nil)
	tidErr := fmt.Errorf("set tenant failed")
	store.On("SetTenantID", ctx, mock.AnythingOfType("bson.ObjectID"), mock.AnythingOfType("string")).Return(tidErr)

	_, err := svc.HandleOAuthCallback(ctx, "github", "code", "state")
	require.ErrorIs(t, err, tidErr)
}

func TestHandleOAuthCallback_LinkByEmail_AddProviderError(t *testing.T) {
	store := new(mockStorage)
	existingUser := &model.User{
		ID:    bson.NewObjectID(),
		Email: "link-err@example.com",
		Tier:  "free",
	}
	mp := &mockProvider{
		name: "google",
		info: &auth.ProviderUserInfo{ExternalID: "g-2", Email: "link-err@example.com", EmailVerified: true},
		tp:   &auth.ProviderTokenPair{AccessToken: "a", RefreshToken: "r"},
	}
	svc := newTestService(t, store, mp)
	svc.registry = newMockRegistry(mp)
	ctx := context.Background()

	store.On("FindByProvider", ctx, "google", "g-2").Return(nil, errx.NotFound("not found"))
	store.On("FindByEmail", ctx, "link-err@example.com").Return(existingUser, nil)
	addErr := fmt.Errorf("add provider failed")
	store.On("AddProvider", ctx, existingUser.IDHex(), mock.AnythingOfType("model.AuthProvider")).Return(addErr)

	_, err := svc.HandleOAuthCallback(ctx, "google", "code", "state")
	require.ErrorIs(t, err, addErr)
}

// TestNew verifies the constructor sets all fields correctly.
func TestNew(t *testing.T) {
	store := new(mockStorage)
	rdb := redis.NewClient(&redis.Options{Addr: "localhost:6389"})
	reg := &provider.Registry{}
	log := zap.NewNop()

	auditSvc := audit.NewNoOpService()
	keys := testKeys(t)
	svc := New(store, reg, rdb, keys, nil, auditSvc, log)

	require.NotNil(t, svc)
	assert.Equal(t, store, svc.storage)
	assert.Equal(t, reg, svc.registry)
	assert.Equal(t, rdb, svc.rdb)
	assert.Equal(t, keys, svc.keys)
	assert.Equal(t, log, svc.log)
	assert.NotNil(t, svc.timeFn, "timeFn should default to utc.DefaultTimeFn()")
	assert.Nil(t, svc.emailSender, "emailSender should be nil when not provided")
	assert.Equal(t, auditSvc, svc.auditSvc)
}

// TestSetTimeFn verifies the time function can be overridden for testing.
func TestSetTimeFn(t *testing.T) {
	svc := newTestService(t, new(mockStorage), nil)
	fixedTime := time.Date(2025, 6, 15, 10, 0, 0, 0, time.UTC)

	svc.SetTimeFn(func() time.Time { return fixedTime })

	assert.Equal(t, fixedTime, svc.timeFn())
}

// TestGenerateOAuthState_RedisError verifies that Redis failures are propagated.
func TestGenerateOAuthState_RedisError(t *testing.T) {
	store := new(mockStorage)
	// Use a client pointed at a non-existent address to trigger an error.
	badRdb := redis.NewClient(&redis.Options{Addr: "localhost:1"})
	svc := &Service{
		storage: store,
		rdb:     badRdb,
		log:     zap.NewNop(),
		timeFn:  utc.DefaultTimeFn(),
	}

	_, err := svc.GenerateOAuthState(context.Background(), "github")
	require.Error(t, err)
	assert.ErrorContains(t, err, "store oauth state")
}

// TestHandleMagicLinkRequest_EmptyEmail verifies that empty email returns ErrEmailRequired.
func TestHandleMagicLinkRequest_EmptyEmail(t *testing.T) {
	store := new(mockStorage)
	svc := newTestService(t, store, nil)

	_, err := svc.HandleMagicLinkRequest(context.Background(), "")
	require.Error(t, err)
	assert.ErrorIs(t, err, auth.ErrEmailRequired)
}

// --- Mock email sender ---

type mockEmailSender struct {
	mock.Mock
}

func (m *mockEmailSender) Send(ctx context.Context, to, subject, body string) error {
	args := m.Called(ctx, to, subject, body)
	return args.Error(0)
}

// TestHandleMagicLinkRequest_WithEmailSender verifies that when an EmailSender is configured,
// the service sends an email with the magic link.
func TestHandleMagicLinkRequest_WithEmailSender(t *testing.T) {
	store := new(mockStorage)
	rdb := miniRedis(t) // fresh per test: rate-limit counters must not leak between runs
	reg := provider.NewMockRegistry("email", &mockProvider{name: "email"})
	ml := provider.NewMagicLink(rdb, "http://localhost:3000")
	reg.SetMagicLink(ml)

	sender := new(mockEmailSender)
	svc := &Service{
		storage:     store,
		registry:    reg,
		rdb:         rdb,
		keys:        testKeys(t),
		log:         zap.NewNop(),
		timeFn:      utc.DefaultTimeFn(),
		emailSender: sender,
	}

	sender.On("Send", mock.Anything, "test@example.com", "Sign in to iamhero.dev", mock.AnythingOfType("string")).Return(nil)

	token, err := svc.HandleMagicLinkRequest(context.Background(), "test@example.com")
	require.NoError(t, err)
	assert.NotEmpty(t, token)
	sender.AssertExpectations(t)
}

// TestHandleMagicLinkRequest_NoEmailSender verifies that when no EmailSender is configured,
// the magic link token is still generated without error (dev mode).
func TestHandleMagicLinkRequest_NoEmailSender(t *testing.T) {
	store := new(mockStorage)
	rdb := miniRedis(t) // fresh per test: rate-limit counters must not leak between runs
	reg := provider.NewMockRegistry("email", &mockProvider{name: "email"})
	ml := provider.NewMagicLink(rdb, "http://localhost:3000")
	reg.SetMagicLink(ml)

	svc := &Service{
		storage:  store,
		registry: reg,
		rdb:      rdb,
		keys:     testKeys(t),
		log:      zap.NewNop(),
		timeFn:   utc.DefaultTimeFn(),
	}
	// No email sender set — dev mode

	token, err := svc.HandleMagicLinkRequest(context.Background(), "test@example.com")
	require.NoError(t, err)
	assert.NotEmpty(t, token)
}

// TestHandleMagicLinkRequest_EmailSendError verifies that when email sending fails,
// the error is propagated to the caller.
func TestHandleMagicLinkRequest_EmailSendError(t *testing.T) {
	store := new(mockStorage)
	rdb := miniRedis(t) // fresh per test: rate-limit counters must not leak between runs
	reg := provider.NewMockRegistry("email", &mockProvider{name: "email"})
	ml := provider.NewMagicLink(rdb, "http://localhost:3000")
	reg.SetMagicLink(ml)

	sender := new(mockEmailSender)
	svc := &Service{
		storage:     store,
		registry:    reg,
		rdb:         rdb,
		keys:        testKeys(t),
		log:         zap.NewNop(),
		timeFn:      utc.DefaultTimeFn(),
		emailSender: sender,
	}

	sender.On("Send", mock.Anything, "test@example.com", mock.Anything, mock.Anything).
		Return(fmt.Errorf("SMTP connection refused"))

	_, err := svc.HandleMagicLinkRequest(context.Background(), "test@example.com")
	require.Error(t, err)
	assert.ErrorContains(t, err, "SMTP connection refused")
}

func TestLinkProvider_Success(t *testing.T) {
	store := new(mockStorage)
	mp := &mockProvider{
		name: "github",
		info: &auth.ProviderUserInfo{ExternalID: "ext1", Email: "link@example.com", EmailVerified: true},
		tp:   &auth.ProviderTokenPair{AccessToken: "at", RefreshToken: "rt"},
	}
	svc := newTestService(t, store, mp)
	svc.registry = newMockRegistry(mp)
	ctx := context.Background()

	store.On("AddProvider", ctx, "user-1", mock.AnythingOfType("model.AuthProvider")).Return(nil)

	err := svc.LinkProvider(ctx, "user-1", "github", "code")
	require.NoError(t, err)
	store.AssertExpectations(t)
}

// --- UpdateProfile tests ---

func TestAuthService_UpdateProfile_ValidatesInput(t *testing.T) {
	tests := []struct {
		name  string
		input model.ProfileUpdate
		errFn func(t *testing.T, err error)
	}{
		{
			name:  "display name too long",
			input: model.ProfileUpdate{DisplayName: strPtr(string(make([]byte, 101)))},
			errFn: func(t *testing.T, err error) {
				t.Helper()
				assert.ErrorContains(t, err, "display name")
			},
		},
		{
			name:  "bio too long",
			input: model.ProfileUpdate{Bio: strPtr(string(make([]byte, 501)))},
			errFn: func(t *testing.T, err error) {
				t.Helper()
				assert.ErrorContains(t, err, "bio")
			},
		},
		{
			name:  "invalid avatar URL",
			input: model.ProfileUpdate{AvatarURL: strPtr("not-a-url")},
			errFn: func(t *testing.T, err error) {
				t.Helper()
				assert.ErrorContains(t, err, "avatar URL")
			},
		},
		{
			name:  "invalid digest frequency",
			input: model.ProfileUpdate{Preferences: &model.Preferences{DigestFrequency: "hourly"}},
			errFn: func(t *testing.T, err error) {
				t.Helper()
				assert.ErrorContains(t, err, "digest frequency")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := new(mockStorage)
			svc := newTestService(t, store, nil)

			_, err := svc.UpdateProfile(context.Background(), "any-id", tt.input)
			require.Error(t, err)
			var domainErr *errx.Error
			require.ErrorAs(t, err, &domainErr)
			assert.Equal(t, errx.KindValidation, domainErr.Kind())
			tt.errFn(t, err)
		})
	}
}

func TestAuthService_UpdateProfile_Success(t *testing.T) {
	store := new(mockStorage)
	svc := newTestService(t, store, nil)
	ctx := context.Background()

	userID := bson.NewObjectID().Hex()
	existingUser := &model.User{Email: "user@test.com", DisplayName: "Old"}
	updatedUser := &model.User{Email: "user@test.com", DisplayName: "New"}

	store.On("FindByIDWithTenant", ctx, userID).Return(existingUser, nil).Once()
	name := "New"
	store.On("UpdateProfile", ctx, userID, model.ProfileUpdate{DisplayName: &name}).Return(nil)
	store.On("FindByIDWithTenant", ctx, userID).Return(updatedUser, nil).Once()

	user, err := svc.UpdateProfile(ctx, userID, model.ProfileUpdate{DisplayName: &name})
	require.NoError(t, err)
	assert.Equal(t, "New", user.DisplayName)
	store.AssertExpectations(t)
}

func TestAuthService_UpdateProfile_ValidInput(t *testing.T) {
	// Valid cases that should NOT return validation errors.
	tests := []struct {
		name  string
		input model.ProfileUpdate
	}{
		{name: "valid display name", input: model.ProfileUpdate{DisplayName: strPtr("Alice")}},
		{name: "valid bio", input: model.ProfileUpdate{Bio: strPtr("Hello world")}},
		{name: "valid https avatar", input: model.ProfileUpdate{AvatarURL: strPtr("https://example.com/avatar.png")}},
		{name: "empty avatar clears it", input: model.ProfileUpdate{AvatarURL: strPtr("")}},
		{name: "daily digest", input: model.ProfileUpdate{Preferences: &model.Preferences{DigestFrequency: "daily"}}},
		{name: "weekly digest", input: model.ProfileUpdate{Preferences: &model.Preferences{DigestFrequency: "weekly"}}},
		{name: "none digest", input: model.ProfileUpdate{Preferences: &model.Preferences{DigestFrequency: "none"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := new(mockStorage)
			svc := newTestService(t, store, nil)
			ctx := context.Background()
			userID := bson.NewObjectID().Hex()
			user := &model.User{Email: "user@test.com"}

			store.On("FindByIDWithTenant", ctx, userID).Return(user, nil)
			store.On("UpdateProfile", ctx, userID, tt.input).Return(nil)

			result, err := svc.UpdateProfile(ctx, userID, tt.input)
			require.NoError(t, err)
			assert.NotNil(t, result)
		})
	}
}

// TestIsValidURL verifies URL validation rejects dangerous inputs.
func TestIsValidURL(t *testing.T) {
	tests := []struct {
		name  string
		input string
		valid bool
	}{
		{name: "valid https", input: "https://example.com/avatar.png", valid: true},
		{name: "valid http", input: "http://example.com/avatar.png", valid: true},
		{name: "no scheme", input: "example.com/avatar.png", valid: false},
		{name: "javascript scheme", input: "javascript:alert(1)", valid: false},
		{name: "data URI", input: "data:image/svg+xml,<svg></svg>", valid: false},
		{name: "scheme only no host", input: "https://", valid: false},
		{name: "ftp scheme", input: "ftp://example.com/file", valid: false},
		{name: "empty string", input: "", valid: false},
		{name: "relative path", input: "/images/avatar.png", valid: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.valid, isValidURL(tt.input))
		})
	}
}

func strPtr(s string) *string { return &s }
