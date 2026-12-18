package views

import (
	"time"

	"iamhero.dev/internal/agentevent/model"
)

// SessionsView is the data of the project's "agent sessions" panel.
type SessionsView struct {
	// ProjectID and ProjectKey come from the parsed project; safe in URLs.
	ProjectID  string
	ProjectKey string
	Sessions   []model.ProjectSession
}

// shortSession is the first 8 characters of a session id, enough to tell
// sessions apart on one page.
func shortSession(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// span renders first → last in UTC, the date only once when both are on
// the same day ("2026-11-26 11:33 → 19:24"), so a phone row stays short.
func span(first, last time.Time) string {
	f, l := first.UTC(), last.UTC()
	if f.Format("2006-01-02") == l.Format("2006-01-02") {
		return f.Format("2006-01-02 15:04") + " → " + l.Format("15:04")
	}
	return f.Format("2006-01-02 15:04") + " → " + l.Format("2006-01-02 15:04")
}
