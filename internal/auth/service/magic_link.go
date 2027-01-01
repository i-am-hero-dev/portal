package service

import (
	"context"
	"fmt"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/internal/auth/provider"
	"iamhero.dev/pkg/demomode"
	emailpkg "iamhero.dev/pkg/email"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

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
		logctx.L(ctx, s.log).Warn("magic link rate limited", zap.String("emailHash", emailHash(email)))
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
			logctx.L(ctx, s.log).Error("failed to send magic link email",
				zap.String("emailHash", emailHash(email)),
				zap.Error(sendErr),
			)
			return "", fmt.Errorf("send magic link email: %w", sendErr)
		}
		logctx.L(ctx, s.log).Info("magic link email queued", zap.String("emailHash", emailHash(email)))
	case s.logMagicLinks:
		logctx.L(ctx, s.log).Info("magic link generated (no SMTP configured, dev/test only)",
			zap.String("emailHash", emailHash(email)),
			zap.String("link", link),
		)
	default:
		// No SMTP and not dev/test: the link would only be in the log, and a
		// log is not a place for a credential. Say so and send nothing.
		logctx.L(ctx, s.log).Warn("magic link not delivered: no SMTP configured", zap.String("emailHash", emailHash(email)))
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

	logctx.L(ctx, s.log).Info("user authenticated via magic link",
		zap.String("userID", user.IDHex()),
		zap.String("emailHash", emailHash(user.Email)),
	)

	return user, nil
}
