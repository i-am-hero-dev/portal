// Package views renders the admin page.
package views

import (
	"fmt"
	"net/url"
	"time"

	"iamhero.dev/internal/admin/model"
	bmodel "iamhero.dev/internal/billing/model"
)

// otherTier is the level the row's button switches to.
func otherTier(t bmodel.RateTier) bmodel.RateTier {
	if t == bmodel.RateAdvanced {
		return bmodel.RateSimple
	}
	return bmodel.RateAdvanced
}

// rateText is "300 requests a minute" for a level, so the row says what the
// level means in numbers, taken from the same place the limiter reads.
func rateText(t bmodel.RateTier) string {
	return fmt.Sprintf("%d requests a minute per token", t.RPM())
}

// tierURL is the POST address of one user's level; the id is a hex id from
// our own database, escaped anyway.
func tierURL(u model.User) string {
	return "/admin/users/" + url.PathEscape(u.ID) + "/rate-tier"
}

// detailURL is the address of one user's page; the id comes from our own
// database and is escaped anyway.
func detailURL(u model.User) string { return "/admin/users/" + url.PathEscape(u.ID) }

// dayText is a date, "2026-12-01".
func dayText(t time.Time) string { return t.UTC().Format("2006-01-02") }

// seenText is when the account was last seen, "never" for an account that
// was never tracked.
func seenText(t *time.Time) string {
	if t == nil {
		return "never"
	}
	return dayText(*t)
}

// taskCountText is "1 task" / "7 tasks".
func taskCountText(n int64) string { return plural(n, "task", "tasks") }

// rowID is the DOM id htmx swaps the row by.
func rowID(u model.User) string { return "user-" + u.ID }

// PageData feeds the admin page.
type PageData struct {
	Summary *model.Summary
	// Signups is the Sign-ups panel; nil leaves the panel out.
	Signups *model.SignupStats
	// System is the System panel; nil leaves the panel out.
	System *model.System
	// Users is the Users panel rows (capped, newest first); Query is the
	// e-mail part they were filtered by, shown back in the search field.
	Users []model.User
	Query string
	// Pages is the takedown panel; PagesOn is false when it is not wired.
	Pages   PagesData
	PagesOn bool
}

// PagesData feeds the Pages panel: what is switched off now, and the line
// that says what the last action did.
type PagesData struct {
	Items []model.Takedown
	Msg   string
}

// stat is one cell of the summary row: a label, the number and a note.
type stat struct {
	Label, Value, Note string
}

// stats lists the summary cells in the order of the mockup.
func stats(s *model.Summary) []stat {
	return []stat{
		{"users", fmt.Sprint(s.Users), fmt.Sprintf("+%d in 7 days", s.NewUsers7d)},
		{"active 7d", fmt.Sprint(s.Active7d), "signed in or API"},
		{"agent runs 7d", fmt.Sprint(s.Runs7d), plural(s.Runners, "runner", "runners")},
		{"API tokens", fmt.Sprint(s.Tokens), "still valid"},
		{"files", fmt.Sprint(s.Attachments), "attachments"},
	}
}

// plural writes "1 runner" / "3 runners".
func plural(n int64, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// countText is the number of rows, "100+" when the list hit its cap and more
// accounts may exist.
func countText(n int) string {
	if n >= model.MaxUsers {
		return fmt.Sprintf("%d+", model.MaxUsers)
	}
	return fmt.Sprint(n)
}

// takedownName is what a switched-off line is called: the page title and
// slug, or the account (its e-mail, or its id when the e-mail is unknown).
func takedownName(t model.Takedown) string {
	if t.Label != "" {
		return t.Label
	}
	return t.Value
}

// reasonText shows the owner's note, or says there is none.
func reasonText(r string) string {
	if r == "" {
		return "no reason noted"
	}
	return r
}
