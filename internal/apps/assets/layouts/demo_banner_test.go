package layouts_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/a-h/templ"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/apps/assets/layouts"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/utc"
)

func render(t *testing.T, ctx context.Context, c templ.Component) string {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, c.Render(ctx, &b))
	return b.String()
}

func TestDemoBanner_SaysSharedResetsAndWhenAndLinksToSignIn(t *testing.T) {
	before := demomode.NextReset(utc.Now()).Format("15:04")
	out := render(t, demomode.With(context.Background()), layouts.DemoBanner())
	after := demomode.NextReset(utc.Now()).Format("15:04") // the hour may turn while rendering
	assert.Contains(t, out, "Shared demo")
	assert.Contains(t, out, "resets every hour")
	assert.True(t, bytes.Contains([]byte(out), []byte("next reset <span class=\"whitespace-nowrap\">"+before+" UTC")) || bytes.Contains([]byte(out), []byte("next reset <span class=\"whitespace-nowrap\">"+after+" UTC")), out)
	assert.Contains(t, out, `href="/login"`)
	assert.Contains(t, out, "Sign in")
}

func TestDemoBanner_AbsentForEverybodyElse(t *testing.T) {
	assert.NotContains(t, render(t, context.Background(), layouts.DemoBanner()), "Shared demo")
}

// The banner is part of the app chrome, so every page of a demo session has it.
func TestDashboard_ShowsTheBannerInADemoSessionOnly(t *testing.T) {
	page := func(ctx context.Context) string {
		return render(t, templ.WithChildren(ctx, templ.Raw("<p>content</p>")), layouts.Dashboard("Today"))
	}
	in := page(demomode.With(context.Background()))
	out := page(context.Background())
	assert.Contains(t, in, `data-testid="demo-banner"`)
	assert.NotContains(t, out, `data-testid="demo-banner"`)
	assert.Contains(t, in, "<p>content</p>")
}

func TestSettingsLinksFor_HidesWhatADemoSessionMayNotOpen(t *testing.T) {
	hrefs := func(ctx context.Context) []string {
		links := layouts.SettingsLinksFor(ctx)
		out := make([]string, 0, len(links))
		for _, l := range links {
			out = append(out, l.Href)
		}
		return out
	}
	assert.Contains(t, hrefs(context.Background()), "/settings/runners")
	demo := hrefs(demomode.With(context.Background()))
	for _, blocked := range []string{"/settings/tokens", "/settings/runners", "/settings/hook-login", "/settings/webhooks", "/billing", "/profile"} {
		assert.NotContains(t, demo, blocked)
	}
	assert.Contains(t, demo, "/settings/calibration")
}
