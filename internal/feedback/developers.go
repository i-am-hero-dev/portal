// Package feedback — developers.go answers "is the caller an iamhero
// developer?" for API-token requests (MCP), the same allowlist the
// Settings → Feedback page uses (FEEDBACK_ADMIN_EMAILS).
package feedback

import (
	"context"
	"slices"
	"strings"

	"iamhero.dev/pkg/tenant"
)

// developers is the allowlist plus a way to find the caller's email.
type developers struct {
	admins []string // lower-case emails
	email  EmailLookup
}

// SetDevelopers enables developer tools for tokens whose owner's email is
// in admins. The tenant id is the owner's user id (one user per tenant),
// so email(ctx, tenantID) finds the owner of any token of that account.
func (s *Service) SetDevelopers(admins []string, email EmailLookup) {
	norm := make([]string, 0, len(admins))
	for _, a := range admins {
		if a = strings.ToLower(strings.TrimSpace(a)); a != "" {
			norm = append(norm, a)
		}
	}
	if len(norm) == 0 || email == nil {
		s.devs = nil
		return
	}
	s.devs = &developers{admins: norm, email: email}
}

// Developer returns the caller's developer email, or "" when the caller is
// not a developer (or developers are not configured). A lookup error means
// "not a developer": the tools stay closed rather than open by accident.
func (s *Service) Developer(ctx context.Context) string {
	if s.devs == nil {
		return ""
	}
	tid := tenant.Get(ctx)
	if tid == "" {
		return ""
	}
	addr, err := s.devs.email(ctx, tid)
	if err != nil {
		return ""
	}
	addr = strings.ToLower(addr)
	if slices.Contains(s.devs.admins, addr) {
		return addr
	}
	return ""
}
