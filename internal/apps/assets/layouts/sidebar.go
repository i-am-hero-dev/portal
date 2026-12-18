// Package layouts — sidebar.go holds the data for the GTD navigation.
package layouts

import "strings"

// NavLink is one entry of the sidebar.
type NavLink struct {
	Href  string
	Label string
	// Key is the hotkey digit shown before the label ("" = none).
	Key string
	// KeySlot keeps the hotkey column empty for a link without a digit in a
	// list where the others have one, so all labels line up.
	KeySlot bool
	Count   int // 0 hides the badge
	// Alert renders the badge in the warning color (overdue, review due).
	Alert bool
	// Active marks the current page (aria-current="page").
	Active bool
}

// SidebarData is rendered by SidebarNav. Counts arrive via the
// /gtd/sidebar fragment; the static first paint has none.
type SidebarData struct {
	Main         []NavLink
	Perspectives []NavLink
	Settings     []NavLink
	// Contexts lists the busiest plain contexts with their available
	// counts (HERO-317); ContextsMore is how many more are in use, shown as
	// a "+N more" row linking to the contexts page.
	Contexts     []ContextLink
	ContextsMore int
	// Projects is the flat active-project list, used only when the user
	// has no areas (otherwise the projects sit inside Areas).
	Projects []ProjectLink
	// Areas groups projects by area; nil when the user has no areas.
	Areas []AreaGroup
	// Focus is the focused area ("" = all).
	Focus string
}

// StaticSidebar is the first paint before counts load.
func StaticSidebar() SidebarData {
	return SidebarData{Main: MainLinks(nil, 0, 0), Settings: SettingsLinks()}
}

// SettingsLinks are the account pages below the views.
func SettingsLinks() []NavLink {
	return []NavLink{{Href: "/settings/access", Label: "Access"}, {Href: "/settings/runners", Label: "Runners"}, {Href: "/settings/tiers", Label: "Tiers"}, {Href: "/sessions", Label: "Sessions"}, {Href: "/settings/webhooks", Label: "Webhooks"}, {Href: "/settings/pages", Label: "Pages"}, {Href: "/settings/calibration", Label: "Calibration"}, {Href: "/settings/feedback", Label: "Feedback"}, {Href: "/billing", Label: "Billing"}, {Href: "/profile", Label: "Profile"}}
}

// accessPaths are the pages that belong to "Access": the page of cards and
// the pages of its flows (approve a sign-in, connect a computer, API tokens).
var accessPaths = []string{"/settings/access", "/settings/browsers", "/settings/hook-login", "/settings/tokens", "/approve"}

// isAccessPath reports whether path is one of accessPaths or below one.
func isAccessPath(path string) bool {
	for _, p := range accessPaths {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

// MarkActive flags the link whose href equals path (the page being viewed).
//
// The Access link also lights on the pages of its flows, so the sidebar
// still says where you are on /approve or /settings/tokens.
func (d *SidebarData) MarkActive(path string) {
	if isAccessPath(path) {
		path = "/settings/access"
	}
	for _, list := range [][]NavLink{d.Main, d.Perspectives, d.Settings} {
		for i := range list {
			list[i].Active = list[i].Href == path
		}
	}
}

// MainLinks builds the views list. The digit is the hotkey (static/js/app.js)
// and the order matches the mockup. Counts nil = no badges. Overdue is the
// only red count: it is what needs attention.
func MainLinks(counts map[string]int, inbox, review int) []NavLink {
	c := func(k string) int {
		if counts == nil {
			return 0
		}
		return counts[k]
	}
	return []NavLink{
		{Key: "1", Href: "/inbox", Label: "inbox", Count: inbox},
		{Key: "2", Href: "/next", Label: "next actions", Count: c("available")},
		{Key: "3", Href: "/today", Label: "today", Count: c("today")},
		{Key: "4", Href: "/flagged", Label: "flagged", Count: c("flagged")},
		{Key: "5", Href: "/forecast", Label: "forecast"},
		{Key: "6", Href: "/overdue", Label: "overdue", Count: c("overdue"), Alert: true},
		{Key: "7", Href: "/review", Label: "review", Count: review, Alert: review > 0},
		{Key: "8", Href: "/someday", Label: "someday"}, // parked ideas (HERO-147)
	}
}
