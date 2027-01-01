// Package views renders the API token settings page.
package views

import (
	"fmt"
	"time"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/utc"
)

// TokensPageData is the data for the token settings page.
type TokensPageData struct {
	// Tokens are the active ones; Revoked is filled only when ShowRevoked
	// (?revoked=1), RevokedCount always (a count query, HERO-245).
	Tokens       []*model.Token
	Revoked      []*model.Token
	RevokedCount int
	ShowRevoked  bool
	// MemberKeys are the other members' keys, filled only for the owner of a
	// shared tenant.
	MemberKeys []MemberKeyRow
	// MemberNotice is Notice for that list, shown in its panel.
	MemberNotice string
	// NewToken is the plain value of a token just created; shown once.
	NewToken string
	// Areas are the project areas in use, offered as the token's limit.
	Areas []string
	// Notice is a one-line result of an action ("2 unused tokens revoked").
	Notice string
}

// MemberKeyRow is another member's key with the member's name.
type MemberKeyRow struct {
	apitoken.MemberKey
	Member string
}

// Confirm is the question before revoking: it names the row that was pressed.
func (k *MemberKeyRow) Confirm() string {
	what := "The agent or script using it stops working in this tenant."
	if k.Computer {
		what = "It is a computer's key: Claude Code on that machine loses this tenant until it signs in again. A runner there has a pairing of its own and keeps working."
	}
	return "Revoke key " + k.KeyID + " of " + k.Member + "? " + what
}

// decides marks the scopes that decide for the project, not for one task.
func decides(scope string) bool {
	return scope == model.ScopeReleasesWrite || scope == model.ScopeOrchestratorManage
}

// IsStale reports whether nobody used t for apitoken.StaleAfter (or, never
// used, it is that old): such rows get a STALE chip and are what "Revoke
// unused" removes (HERO-266). Run tokens are never stale.
func IsStale(t *model.Token, now time.Time) bool {
	if t.RevokedAt != nil || t.IsRun() {
		return false
	}
	last := t.CreatedAt
	if t.LastUsedAt != nil {
		last = *t.LastUsedAt
	}
	return now.Sub(last) >= apitoken.StaleAfter
}

// StaleCount counts the stale tokens in ts.
func StaleCount(ts []*model.Token) int {
	now, n := utc.Now(), 0
	for _, t := range ts {
		if IsStale(t, now) {
			n++
		}
	}
	return n
}

// Age is a short "how long ago" for the token row: "today", "3d", "5mo".
func Age(at time.Time) string {
	d := utc.Now().Sub(at)
	switch {
	case d < 24*time.Hour:
		return "today"
	case d < 60*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	default:
		return fmt.Sprintf("%dmo ago", int(d.Hours()/24/30))
	}
}

// Expiry describes when an OAuth token's access value ends ("" for tokens
// that do not expire).
func Expiry(t *model.Token) string {
	if t.AccessExpiresAt == nil {
		return ""
	}
	d := t.AccessExpiresAt.Sub(utc.Now())
	if d <= 0 {
		return "expired · renews on next refresh"
	}
	return fmt.Sprintf("renews in %dd", int(d.Hours()/24)+1)
}

// tokensURL is where the live lists of the page come from.
func tokensURL(d *TokensPageData) string {
	if d.ShowRevoked {
		return "/settings/tokens?revoked=1"
	}
	return "/settings/tokens"
}
