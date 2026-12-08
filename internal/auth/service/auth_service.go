// Package service implements authentication business logic.
package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"iamhero.dev/internal/audit"
	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/internal/auth/provider"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/demomode"
	emailpkg "iamhero.dev/pkg/email"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

var _ auth.AuthService = (*Service)(nil)

const (
	oauthStatePrefix = "oauth_state:"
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

// SetTimeFn sets the time function for testing.
func (s *Service) SetTimeFn(timeFn func() time.Time) {
	s.timeFn = timeFn
}

// SetLogMagicLinks allows logging the magic link when no SMTP is configured.
// Wiring turns it on for APP_ENV development/test only.
func (s *Service) SetLogMagicLinks(on bool) { s.logMagicLinks = on }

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
// Uses GET + DEL instead of GETDEL for compatibility with Redis < 6.2.
func (s *Service) ValidateOAuthState(ctx context.Context, state string) (string, error) {
	key := oauthStatePrefix + state
	providerName, err := s.rdb.Get(ctx, key).Result()
	if err != nil {
		return "", auth.ErrInvalidToken
	}
	s.rdb.Del(ctx, key)
	return providerName, nil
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

	s.log.Info("user authenticated",
		zap.String("userID", user.IDHex()),
		zap.String("provider", providerName),
		zap.String("emailHash", emailHash(user.Email)),
	)

	return user, nil
}

// HandleMagicLinkRequest generates a magic link token for the given email.
// When an EmailSender is configured, it sends the link via email.
// Otherwise, it logs the link (dev mode).
func (s *Service) HandleMagicLinkRequest(ctx context.Context, email string) (string, error) {
	if email == "" {
		return "", auth.ErrEmailRequired
	}

	email = normalizeEmail(email)
	if err := emailpkg.Validate(email); err != nil {
		return "", errx.Validation("invalid email: " + err.Error())
	}

	// The shared demo account (HERO-259) is entered through "Try the demo",
	// never by mail: no sign-in link goes to its address.
	if email == strings.ToLower(demomode.Email) {
		return "", errx.Validation("this address belongs to the shared demo: use \"Try the demo\" on the home page")
	}

	ml := s.registry.MagicLink()
	ok, err := ml.Allow(ctx, auth.ClientIP(ctx), email)
	if err != nil {
		return "", fmt.Errorf("magic link rate limit: %w", err)
	}
	if !ok {
		s.log.Warn("magic link rate limited", zap.String("emailHash", emailHash(email)))
		return "", auth.ErrRateLimited
	}

	token, err := ml.GenerateToken(ctx, email)
	if err != nil {
		return "", fmt.Errorf("generate magic link: %w", err)
	}

	link := ml.LinkURL(token)

	switch {
	case s.emailSender != nil:
		body := provider.MagicLinkEmailBody(link)
		if sendErr := s.emailSender.Send(ctx, email, "Sign in to iamhero.dev", body); sendErr != nil {
			s.log.Error("failed to send magic link email",
				zap.String("emailHash", emailHash(email)),
				zap.Error(sendErr),
			)
			return "", fmt.Errorf("send magic link email: %w", sendErr)
		}
		s.log.Info("magic link email sent", zap.String("emailHash", emailHash(email)))
	case s.logMagicLinks:
		s.log.Info("magic link generated (no SMTP configured, dev/test only)",
			zap.String("emailHash", emailHash(email)),
			zap.String("link", link),
		)
	default:
		// No SMTP and not dev/test: the link would only be in the log, and a
		// log is not a place for a credential. Say so and send nothing.
		s.log.Warn("magic link not delivered: no SMTP configured", zap.String("emailHash", emailHash(email)))
	}

	return token, nil
}

// HandleMagicLinkVerify validates a magic link token and authenticates the user.
func (s *Service) HandleMagicLinkVerify(ctx context.Context, token string) (*model.User, error) {
	ml := s.registry.MagicLink()
	email, err := ml.ValidateToken(ctx, token)
	if err != nil {
		return nil, auth.ErrInvalidToken
	}

	user, err := s.findOrCreateUserByEmail(ctx, email)
	if err != nil {
		return nil, err
	}

	s.log.Info("user authenticated via magic link",
		zap.String("userID", user.IDHex()),
		zap.String("emailHash", emailHash(user.Email)),
	)

	return user, nil
}

// LinkProvider links an additional auth provider to an existing user.
func (s *Service) LinkProvider(ctx context.Context, userID, providerName, code string) error {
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

	s.log.Info("provider linked",
		zap.String("userID", userID),
		zap.String("provider", providerName),
	)

	return nil
}
