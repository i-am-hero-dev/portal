// Package model holds the data the owner-only admin page shows.
package model

import "time"

// Summary is the one-glance state of the whole installation: every account
// counted together, nothing per user (that is the Users panel, a later step).
type Summary struct {
	// Users is every real account; the shared demo account is not counted.
	Users int64
	// NewUsers7d is how many of them signed up in the last 7 days.
	NewUsers7d int64
	// Active7d is accounts seen (signed in or through an API token) in the
	// last 7 days; it comes from the debounced last-seen mark.
	Active7d int64
	// Runs7d is agent runs created in the last 7 days.
	Runs7d int64
	// Runners is paired, not revoked, runners.
	Runners int64
	// Tokens is live API tokens: not revoked and not tied to one agent run
	// (a run token lives minutes and would only add noise).
	Tokens int64
	// Attachments is stored files.
	Attachments int64
	// Since is the start of the 7-day window the "7d" numbers cover.
	Since time.Time
}
