package model

import (
	"net/url"
	"strings"
	"time"

	authmodel "iamhero.dev/internal/auth/model"
	bmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
)

// User is one row of the admin Users panel: who the account is, which plan it
// is on, where it came from and which request-rate level the owner gave it.
type User struct {
	// ID is the user's id (hex), also the id of their tenant.
	ID    string
	Email string
	// RateTier is simple or advanced; an empty stored value reads as simple.
	RateTier bmodel.RateTier
	// Plan is the capacity plan; an account with no subscription is free, as
	// the billing service reads it.
	Plan      bmodel.Plan
	CreatedAt time.Time
	// LastSeenAt is nil for accounts that were never tracked.
	LastSeenAt *time.Time
	// Source is the short "country · referrer · utm" of the sign-up record;
	// empty for accounts made before it was recorded. Untrusted text.
	Source string
	// Tasks is how many live tasks the account holds.
	Tasks int64
}

// UserDetail is the page of one account: the row plus the sign-up record, the
// counts and the plan usage of today.
type UserDetail struct {
	User
	DisplayName string
	// Providers are the sign-in methods linked to the account.
	Providers []string
	// Signup is nil for accounts made before the record existed. Every field
	// of it came from the visitor's browser: show it escaped, never in a URL.
	Signup *authmodel.Signup
	// Projects, Runners and Tokens are what the account holds now (live
	// projects, runners not revoked, API tokens still valid).
	Projects, Runners, Tokens int64
	// Usage is the plan and today's use, nil when it could not be read.
	Usage *entitlements.Usage
}

// MaxUsers caps the Users panel; the owner narrows a longer list by e-mail.
const MaxUsers = 100

// SourceOf is the one-line source of a sign-up: country, referrer host (the
// full address is on the user page), and utm_source, whichever are set, joined with " · ". Empty when the
// record is missing or has none of them ("direct").
func SourceOf(s *authmodel.Signup) string {
	if s == nil {
		return ""
	}
	var parts []string
	for _, p := range []string{s.Country, referrerHost(s.Referrer), s.UTMSource} {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " · ")
}

// referrerHost shortens a referrer address to its host so a row stays short;
// text that is not an address is cut to a sane length and kept.
func referrerHost(ref string) string {
	ref = strings.TrimSpace(ref)
	if u, err := url.Parse(ref); err == nil && u.Host != "" {
		return u.Host
	}
	if r := []rune(ref); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return ref
}
