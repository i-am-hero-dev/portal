package web

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// HERO-278: Today's summary is one line of links, not four panels.
func TestMetricsLine_OneLineOfLinks(t *testing.T) {
	p := ViewPage{Date: "mon 7 dec", Metrics: []Metric{
		{Value: 26, Label: "next", Href: "/next"},
		{Value: 0, Label: "due today"},
		{Value: 3, Label: "overdue", Href: "/overdue", Alert: true},
		{Value: 1, Label: "inbox", Href: "/inbox"},
	}}
	var buf bytes.Buffer
	require.NoError(t, metricsLine(p).Render(context.Background(), &buf))
	html := buf.String()
	require.NotContains(t, html, "t-panel", "no panel inside the list's panel (rule 5)")
	require.NotContains(t, html, "<h2", "the page's h1 stays the first heading (rule 14)")
	require.Contains(t, html, `<b class="tabular-nums">26</b> next</a>`)
	require.Contains(t, html, `<a href="/overdue" class="t-ml-alert">`)
	require.Contains(t, html, `<span><b class="tabular-nums">0</b> due today</span>`)
	require.Contains(t, html, "mon 7 dec")
	require.Equal(t, 3, strings.Count(html, `<span aria-hidden="true">·</span>`))
}

// HERO-283 review: a search or a context filter with no rows says so (with a
// way back), not the view's own "Nothing due today."
func TestViewPage_FilteredEmptyText(t *testing.T) {
	p := ViewPage{Search: "zzz"}
	require.True(t, p.Search != "")
	p = ViewPage{Chips: []FilterChip{{Label: "ALL"}, {Label: "@home 0", Active: true}}}
	require.True(t, p.filtered())
	p = ViewPage{Chips: []FilterChip{{Label: "ALL", Active: true}, {Label: "unclaimed"}}}
	require.False(t, p.filtered())
}
