package layouts

import (
	"context"

	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/utc"
)

// demoResetClock is the time the banner shows as "next reset": the top of the
// next UTC hour, the moment the waiter's schedule fires. UTC and not the
// visitor's zone, because the server does not know it and a wrong local time
// would be worse than a labelled UTC one.
func demoResetClock() string {
	return demomode.NextReset(utc.Now()).Format("15:04") + " UTC"
}

// StaticSidebarFor is StaticSidebar for the first paint of a request: a demo
// session is not offered links that answer 403.
func StaticSidebarFor(ctx context.Context) SidebarData {
	return SidebarData{Main: MainLinks(nil, 0, 0), Settings: SettingsLinksFor(ctx)}
}

// SettingsLinksFor is SettingsLinks without the pages a demo session may not
// open (tokens, runners, billing, profile ...): a visitor is not offered a
// link that answers 403. The 403 itself stays as the wall (demo.Restrict).
func SettingsLinksFor(ctx context.Context) []NavLink {
	all := SettingsLinks()
	if !demomode.Active(ctx) {
		return all
	}
	out := make([]NavLink, 0, len(all))
	for _, l := range all {
		if !demomode.Restricted("GET", l.Href) {
			out = append(out, l)
		}
	}
	return out
}
