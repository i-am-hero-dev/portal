package service

import (
	"context"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/auth"
	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/logctx"
)

// SetTimeFn sets the time function for testing.
func (s *Service) SetTimeFn(timeFn func() time.Time) {
	s.timeFn = timeFn
}

// SetLogMagicLinks allows logging the magic link when no SMTP is configured.
// Wiring turns it on for APP_ENV development/test only.
func (s *Service) SetLogMagicLinks(on bool) { s.logMagicLinks = on }

// SetSignupHook sets who is told about new users (the owner's notice).
func (s *Service) SetSignupHook(h auth.SignupHook) { s.onSignup = h }

// SetTenants sets who makes the personal tenant of a new user; without it
// (unit tests, tools) no tenant record is made.
func (s *Service) SetTenants(t auth.TenantProvisioner) { s.tenants = t }

// provisionTenant makes the personal tenant of a user that was just created.
// A failure is logged at error level and does not fail the sign-in: the user
// exists, the call is idempotent, and whoever needs the tenant next (the tenant
// switcher) makes it again. Failing here would leave a user that can sign in
// only half the time.
func (s *Service) provisionTenant(ctx context.Context, u *model.User) {
	if s.tenants == nil {
		return
	}
	if err := s.tenants.EnsurePersonal(ctx, u.IDHex()); err != nil {
		logctx.L(ctx, s.log).Error("personal tenant not created", zap.String("userID", u.IDHex()), zap.Error(err))
	}
}

// signupOf is the signup record for a user created now by provider: the
// request details the handler put on the context, plus the provider.
func signupOf(ctx context.Context, provider string) *model.Signup {
	sg := auth.SignupFrom(ctx)
	sg.Provider = provider
	return &sg
}

// announceSignup calls the hook for a user that was just created. A failing
// hook is logged: the user is signed in either way, and the notice is a
// courtesy to the owner, not part of the account.
func (s *Service) announceSignup(ctx context.Context, u *model.User) {
	if s.onSignup == nil {
		return
	}
	if err := s.onSignup(ctx, u); err != nil {
		logctx.L(ctx, s.log).Warn("new user notice not started", zap.String("userID", u.IDHex()), zap.Error(err))
	}
}
