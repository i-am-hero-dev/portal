// Package service implements authentication business logic.
package service

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"iamhero.dev/internal/audit"
	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/internal/auth/provider"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

var _ auth.AuthService = (*Service)(nil)

const (
	oauthStatePrefix = "oauth_state:"
	linkStatePrefix  = "link_state:"
	oauthStateTTL    = 10 * time.Minute

	// MaxDisplayNameLength is the maximum allowed length for a user's display name.
	MaxDisplayNameLength = 100
	// MaxBioLength is the maximum allowed length for a user's bio.
	MaxBioLength = 500
)

// Service implements AuthService.
type Service struct {
	storage  auth.UserStorage
	registry *provider.Registry
	rdb      *redis.Client
	// keys seal the provider tokens (HERO-268); nil (dev without a valid
	// ENCRYPTION_KEY) makes an OAuth sign-in fail, as a bad key did before.
	keys        *crypto.Keyring
	log         *zap.Logger
	timeFn      func() time.Time
	emailSender auth.EmailSender // nil when SMTP is not configured
	auditSvc    audit.Service

	// logMagicLinks lets the sign-in link itself be written to the log. The
	// link IS a credential, so this is on only in APP_ENV development/test
	// (where there is no SMTP); see SetLogMagicLinks.
	logMagicLinks bool

	// onSignup is told about every new user (nil: nobody is); see SetSignupHook.
	onSignup auth.SignupHook

	// tenants makes the personal tenant of a new user (nil: none is made); see SetTenants.
	tenants auth.TenantProvisioner
}

// New creates a new auth service.
// emailSender may be nil — when nil, magic link tokens are generated but emails
// are not sent (dev mode logs the link instead).
func New(storage auth.UserStorage, registry *provider.Registry, rdb *redis.Client, keys *crypto.Keyring, emailSender auth.EmailSender, auditSvc audit.Service, log *zap.Logger) *Service {
	return &Service{
		storage:     storage,
		registry:    registry,
		rdb:         rdb,
		keys:        keys,
		log:         log,
		timeFn:      utc.DefaultTimeFn(),
		emailSender: emailSender,
		auditSvc:    auditSvc,
	}
}

// GenerateOAuthState creates a CSRF state token and stores it in Redis.
func (s *Service) GenerateOAuthState(ctx context.Context, providerName string) (string, error) {
	state := generateRandomHex(32)
	key := oauthStatePrefix + state
	if err := s.rdb.Set(ctx, key, providerName, oauthStateTTL).Err(); err != nil {
		return "", fmt.Errorf("store oauth state: %w", err)
	}
	return state, nil
}

// ValidateOAuthState validates and consumes a CSRF state token.
// GETDEL makes it atomic: two concurrent callbacks with one state cannot both
// win (Redis 7 is deployed, HERO-364).
func (s *Service) ValidateOAuthState(ctx context.Context, state string) (string, error) {
	key := oauthStatePrefix + state
	providerName, err := s.rdb.GetDel(ctx, key).Result()
	if err != nil {
		return "", auth.ErrInvalidToken
	}
	return providerName, nil
}

// NewLinkState creates the single-use state a provider link must carry
// (HERO-325). It is stored server-side under the user and provider, so it is
// useless to anyone else and to any other provider.
func (s *Service) NewLinkState(ctx context.Context, userID, providerName string) (string, error) {
	if areascope.From(ctx) != nil || demomode.Active(ctx) {
		return "", errx.Forbidden("this sign-in cannot link a provider")
	}
	state := generateRandomHex(32)
	if err := s.rdb.Set(ctx, linkStatePrefix+state, userID+"|"+providerName, oauthStateTTL).Err(); err != nil {
		return "", fmt.Errorf("store link state: %w", err)
	}
	return state, nil
}

// ConsumeLinkState spends the state with GETDEL (atomic: one use) and checks
// it was issued to this user for this provider.
func (s *Service) ConsumeLinkState(ctx context.Context, userID, providerName, state string) error {
	if state == "" {
		return auth.ErrInvalidToken
	}
	got, err := s.rdb.GetDel(ctx, linkStatePrefix+state).Result()
	if err != nil || got != userID+"|"+providerName {
		return auth.ErrInvalidToken
	}
	return nil
}

// HandleOAuthCallback processes an OAuth callback.
func (s *Service) HandleOAuthCallback(ctx context.Context, providerName, code, _ string) (*model.User, error) {
	p, ok := s.registry.Get(providerName)
	if !ok {
		return nil, errx.Validation("unknown provider: " + providerName)
	}

	userInfo, tokenPair, err := p.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("provider exchange: %w", err)
	}

	user, err := s.findOrCreateUser(ctx, providerName, userInfo, tokenPair)
	if err != nil {
		return nil, err
	}

	logctx.L(ctx, s.log).Info("user authenticated",
		zap.String("userID", user.IDHex()),
		zap.String("provider", providerName),
		zap.String("emailHash", emailHash(user.Email)),
	)

	return user, nil
}

// LinkProvider links an additional auth provider to an existing user.
//
// An area-limited or demo session may not link: a linked identity signs in
// with a fresh unrestricted session, so linking is account takeover (HERO-325).
func (s *Service) LinkProvider(ctx context.Context, userID, providerName, code string) error {
	if areascope.From(ctx) != nil || demomode.Active(ctx) {
		return errx.Forbidden("this sign-in cannot link a provider")
	}
	p, ok := s.registry.Get(providerName)
	if !ok {
		return errx.Validation("unknown provider: " + providerName)
	}

	userInfo, tokenPair, err := p.Exchange(ctx, code)
	if err != nil {
		return fmt.Errorf("provider exchange: %w", err)
	}

	encAccess, encRefresh, err := s.sealTokens(providerName, userInfo.ExternalID, tokenPair)
	if err != nil {
		return err
	}

	ap := model.AuthProvider{
		Type:         providerName,
		ExternalID:   userInfo.ExternalID,
		AccessToken:  encAccess,
		RefreshToken: encRefresh,
		TokenExpiry:  tokenPair.Expiry,
		LinkedAt:     s.timeFn(),
	}

	if err := s.storage.AddProvider(ctx, userID, ap); err != nil {
		return err
	}

	logctx.L(ctx, s.log).Info("provider linked",
		zap.String("userID", userID),
		zap.String("provider", providerName),
	)

	return nil
}
