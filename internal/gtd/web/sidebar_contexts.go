// Package web — sidebar_contexts.go turns the tag index into the Contexts
// panel of the sidebar.
package web

import (
	"iamhero.dev/internal/apps/assets/layouts"
	"iamhero.dev/internal/gtd"
)

// contextLinks lists the busiest plain contexts with their available
// counts (HERO-317): key:value tags and contexts with nothing to do are
// left out, and at most gtd.SidebarContextLimit rows are shown; ALL opens
// the full contexts page. The list is flat, so a nested context shows its
// full key ("errands/hardware"), not just the last part.
// The second result is how many contexts are in use but not listed (shown
// as "+N more", a link to the contexts page).
func contextLinks(snap *gtd.Snapshot) (links []layouts.ContextLink, more int) {
	tags, total := snap.Index.TopContexts(gtd.SidebarContextLimit)
	out := make([]layouts.ContextLink, 0, len(tags))
	for _, t := range tags {
		out = append(out, layouts.FlatContextLink(t.Key, t.Available))
	}
	return out, total - len(out)
}
