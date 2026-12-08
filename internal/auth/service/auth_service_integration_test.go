//go:build integration

// Package service integration tests verify auth service behaviour against a real
// Redis instance spun up via dockertest. MongoDB storage and OAuth providers remain
// mocked because those concerns are orthogonal to state-token management.
package service

import (
	"context"
	"testing"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/internal/auth/provider"
	"iamhero.dev/pkg/dockertool/dockerredis"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// AuthIntegrationSuite runs auth service tests against a real Redis container.
type AuthIntegrationSuite struct {
	suite.Suite
	container *dockerredis.Container
	rdb       *redis.Client
}

func (s *AuthIntegrationSuite) SetupSuite() {
	container, err := dockerredis.Start()
	s.Require().NoError(err)
	s.container = container

	opts, err := redis.ParseURL(container.URI)
	s.Require().NoError(err)
	s.rdb = redis.NewClient(opts)
}

func (s *AuthIntegrationSuite) TearDownSuite() {
	if s.rdb != nil {
		_ = s.rdb.Close()
	}
	if s.container != nil {
		_ = s.container.Stop()
	}
}

// newService creates a Service wired to the real Redis and a fresh mock storage.
func (s *AuthIntegrationSuite) newService(store *mockStorage) *Service {
	return &Service{
		storage: store,
		rdb:     s.rdb,
		keys:    testKeys(s.T()),
		log:     zap.NewNop(),
		timeFn:  utc.DefaultTimeFn(),
	}
}

func TestAuthIntegrationSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	suite.Run(t, new(AuthIntegrationSuite))
}

// --- GenerateOAuthState / ValidateOAuthState ---

func (s *AuthIntegrationSuite) TestGenerateOAuthState_StoresInRedis() {
	svc := s.newService(new(mockStorage))
	ctx := context.Background()

	state, err := svc.GenerateOAuthState(ctx, "github")
	s.Require().NoError(err)
	s.Len(state, 64, "state should be 32 bytes hex-encoded")

	// Confirm the key exists in Redis with the correct value.
	val, err := s.rdb.Get(ctx, oauthStatePrefix+state).Result()
	s.Require().NoError(err)
	s.Equal("github", val)

	// Cleanup so other tests are not affected.
	s.rdb.Del(ctx, oauthStatePrefix+state)
}

func (s *AuthIntegrationSuite) TestValidateOAuthState_ConsumesToken() {
	svc := s.newService(new(mockStorage))
	ctx := context.Background()

	state, err := svc.GenerateOAuthState(ctx, "google")
	s.Require().NoError(err)

	// First validation succeeds and returns the provider name.
	providerName, err := svc.ValidateOAuthState(ctx, state)
	s.Require().NoError(err)
	s.Equal("google", providerName)

	// Second validation fails — token was consumed by GetDel.
	_, err = svc.ValidateOAuthState(ctx, state)
	s.Require().Error(err)
	s.ErrorIs(err, auth.ErrInvalidToken)
}

func (s *AuthIntegrationSuite) TestValidateOAuthState_InvalidState() {
	svc := s.newService(new(mockStorage))

	_, err := svc.ValidateOAuthState(context.Background(), "nonexistent-state-token")
	s.Require().Error(err)
	s.ErrorIs(err, auth.ErrInvalidToken)
}

// --- HandleMagicLinkRequest / HandleMagicLinkVerify ---

// newServiceWithMagicLink wires a real MagicLink provider backed by the same Redis.
func (s *AuthIntegrationSuite) newServiceWithMagicLink(store *mockStorage) *Service {
	svc := s.newService(store)

	ml := provider.NewMagicLink(s.rdb, "http://localhost:3000")
	reg := provider.NewMockRegistry("email", ml)
	reg.SetMagicLink(ml)
	svc.registry = reg

	return svc
}

func (s *AuthIntegrationSuite) TestHandleMagicLinkRequest_Success() {
	svc := s.newServiceWithMagicLink(new(mockStorage))

	token, err := svc.HandleMagicLinkRequest(context.Background(), "user@example.com")
	s.Require().NoError(err)
	s.NotEmpty(token)
}

func (s *AuthIntegrationSuite) TestHandleMagicLinkRequest_EmptyEmail() {
	svc := s.newServiceWithMagicLink(new(mockStorage))

	_, err := svc.HandleMagicLinkRequest(context.Background(), "")
	s.Require().Error(err)
	s.ErrorIs(err, auth.ErrEmailRequired)
}

func (s *AuthIntegrationSuite) TestHandleMagicLinkVerify_ExistingUser() {
	store := new(mockStorage)
	svc := s.newServiceWithMagicLink(store)
	ctx := context.Background()

	token, err := svc.HandleMagicLinkRequest(ctx, "magic@example.com")
	s.Require().NoError(err)

	existingUser := &model.User{ID: bson.NewObjectID(), Email: "magic@example.com"}
	store.On("FindByEmail", ctx, "magic@example.com").Return(existingUser, nil)

	user, err := svc.HandleMagicLinkVerify(ctx, token)
	s.Require().NoError(err)
	s.Equal("magic@example.com", user.Email)
	store.AssertExpectations(s.T())
}

func (s *AuthIntegrationSuite) TestHandleMagicLinkVerify_NewUser() {
	store := new(mockStorage)
	svc := s.newServiceWithMagicLink(store)
	ctx := context.Background()

	token, err := svc.HandleMagicLinkRequest(ctx, "newmagic@example.com")
	s.Require().NoError(err)

	store.On("FindByEmail", ctx, "newmagic@example.com").Return(nil, errx.NotFound("not found"))
	store.On("Create", ctx, mock.AnythingOfType("*model.User")).Return(nil)
	store.On("SetTenantID", ctx, mock.AnythingOfType("bson.ObjectID"), mock.AnythingOfType("string")).Return(nil)

	user, err := svc.HandleMagicLinkVerify(ctx, token)
	s.Require().NoError(err)
	s.Equal("newmagic@example.com", user.Email)
	s.Equal("free", user.Tier)
	store.AssertExpectations(s.T())
}

func (s *AuthIntegrationSuite) TestHandleMagicLinkVerify_InvalidToken() {
	svc := s.newServiceWithMagicLink(new(mockStorage))

	_, err := svc.HandleMagicLinkVerify(context.Background(), "bogus-token")
	s.Require().Error(err)
	s.ErrorIs(err, auth.ErrInvalidToken)
}

func (s *AuthIntegrationSuite) TestHandleMagicLinkVerify_TokenConsumedOnce() {
	store := new(mockStorage)
	svc := s.newServiceWithMagicLink(store)
	ctx := context.Background()

	token, err := svc.HandleMagicLinkRequest(ctx, "once@example.com")
	s.Require().NoError(err)

	existingUser := &model.User{ID: bson.NewObjectID(), Email: "once@example.com"}
	store.On("FindByEmail", ctx, "once@example.com").Return(existingUser, nil)

	// First verify succeeds.
	_, err = svc.HandleMagicLinkVerify(ctx, token)
	s.Require().NoError(err)

	// Second verify fails — token was consumed.
	_, err = svc.HandleMagicLinkVerify(ctx, token)
	s.Require().Error(err)
	s.ErrorIs(err, auth.ErrInvalidToken)
}

func (s *AuthIntegrationSuite) TestHandleMagicLinkVerify_StorageError() {
	store := new(mockStorage)
	svc := s.newServiceWithMagicLink(store)
	ctx := context.Background()

	token, err := svc.HandleMagicLinkRequest(ctx, "storageerr@example.com")
	s.Require().NoError(err)

	dbErr := errx.Internal("db unavailable")
	store.On("FindByEmail", ctx, "storageerr@example.com").Return(nil, dbErr)

	_, err = svc.HandleMagicLinkVerify(ctx, token)
	s.Require().Error(err)
	s.ErrorIs(err, dbErr)
}
