package service

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// NewUser tells the devices of the account tenantID (the owner's) that
// someone signed up. The payload carries only the new user's email and the
// country code, and opens the home page; the full details go by email.
// It returns an error only when the device list cannot be read, so a
// retry never re-sends to devices that already got the push.
func (s *Service) NewUser(ctx context.Context, tenantID, userID, email, country string) error {
	if !s.Enabled() {
		return nil // push is not configured on this server
	}
	subs, err := s.store.ListByTenant(tenant.Set(ctx, tenantID))
	if err != nil {
		return fmt.Errorf("list devices: %w", err)
	}
	if len(subs) == 0 {
		return nil
	}
	body := email
	if country != "" {
		body += " · " + country
	}
	res := s.dispatch(ctx, subs, Payload{
		Title: "New user signed up", Body: truncate(body, 120), URL: "/", Tag: "signup-" + userID,
	})
	logctx.L(ctx, s.log).Info("new user push", zap.String("tenant", tenantID), zap.String("userID", userID),
		zap.Int("sent", res.Sent), zap.Int("gone", res.Gone), zap.Int("failed", res.Failed))
	return nil
}
