package layouts_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/apps/assets/layouts"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/demomode"
)

func hrefs(links []layouts.NavLink) []string {
	out := make([]string, 0, len(links))
	for _, l := range links {
		out = append(out, l.Href)
	}
	return out
}

// Access is one link, the first of Settings; browsers, computers and API
// tokens are cards on its page, not sidebar entries.
func TestSettingsLinks_AccessIsTheFirstAndOnlyAccessLink(t *testing.T) {
	got := hrefs(layouts.SettingsLinks())
	assert.Equal(t, "/settings/access", got[0])
	for _, gone := range []string{"/settings/browsers", "/settings/hook-login", "/settings/tokens"} {
		assert.NotContains(t, got, gone)
	}
}

func TestSidebarNav_HasNoAccessPanel(t *testing.T) {
	d := layouts.StaticSidebarFor(context.Background())
	out := render(t, context.Background(), layouts.SidebarNav(d))
	assert.NotContains(t, out, `aria-label="Access"`)
	assert.Equal(t, 1, strings.Count(out, `href="/settings/access"`))
}

// An area-limited sign-in keeps the link: it can see its own browser there.
func TestSettingsLinksFor_AreaLimitedKeepsAccess(t *testing.T) {
	ctx := areascope.With(context.Background(), &areascope.Scope{Areas: []string{"Work"}})
	assert.Contains(t, hrefs(layouts.SettingsLinksFor(ctx)), "/settings/access")
}

// The demo wall blocks /settings/access, so a demo visitor is not offered it.
func TestSettingsLinksFor_DemoLosesAccess(t *testing.T) {
	assert.NotContains(t, hrefs(layouts.SettingsLinksFor(demomode.With(context.Background()))), "/settings/access")
}

func TestMarkActive_AccessLightsOnItsPagesAndFlows(t *testing.T) {
	for _, p := range []string{"/settings/access", "/settings/browsers", "/settings/hook-login", "/settings/hook-login/code", "/settings/tokens", "/settings/tokens/x", "/approve", "/approve/code"} {
		d := layouts.StaticSidebar()
		d.MarkActive(p)
		assert.True(t, d.Settings[0].Active, p)
		assert.Equal(t, "Access", d.Settings[0].Label)
	}
	d := layouts.StaticSidebar()
	d.MarkActive("/settings/runners")
	assert.False(t, d.Settings[0].Active)
	d.MarkActive("/settings/accessory")
	assert.False(t, d.Settings[0].Active, "a prefix is a path segment, not a string prefix")
}

func TestSidebarNav_AccessIsCurrentOnApprove(t *testing.T) {
	d := layouts.StaticSidebarFor(context.Background())
	d.MarkActive("/approve")
	out := render(t, context.Background(), layouts.SidebarNav(d))
	assert.Contains(t, out, `href="/settings/access" aria-current="page"`)
}
