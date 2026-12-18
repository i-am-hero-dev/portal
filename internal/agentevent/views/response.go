// Package views renders the routing rules panel of the project page.
package views

import "iamhero.dev/internal/agentevent/model"

// RoutesView is the data of the routing panel.
type RoutesView struct {
	// ProjectID is the hex id; the handler parsed it, so it is safe in URLs.
	ProjectID string
	Routes    []RouteRow
	// Events is how many events the project's rules caught so far.
	Events int64
	// Note is a one-line result of the last action ("linked 12 events").
	Note string
}

// RouteRow is one rule as shown.
type RouteRow struct {
	ID      string
	Kind    string
	Pattern string
	// Label names the repo of a multi-repo project ("backend"); optional.
	Label string
	// Pending: a repo proposed through an API token that waits for the
	// owner's Confirm / Reject; ProposedBy is the token's name (HERO-271).
	Pending    bool
	ProposedBy string
}

// KindLabel is the short chip text of a rule kind.
func KindLabel(kind string) string {
	if kind == model.RouteGitRemote {
		return "REPO"
	}
	return "DIR"
}
