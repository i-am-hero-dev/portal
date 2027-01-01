package web

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// A warning is shown as an estimate with a link to the runners page; a hostile
// profile name stays text; no warnings render nothing.
func TestLimitWarningLines_EstimateEscapedAndEmpty(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, limitWarningLines(ViewPage{LimitWarnings: []string{"<img src=x onerror=alert(1)> may run out Sat ~09:00 UTC (estimate), resets Mon 09:00 UTC"}}).Render(context.Background(), &buf))
	html := buf.String()
	require.Contains(t, html, "ESTIMATE")
	require.Contains(t, html, `href="/settings/runners"`)
	require.Equal(t, 1, bytes.Count(buf.Bytes(), []byte("ESTIMATE")), "one chip however many lines")
	require.Contains(t, html, "&lt;img src=x")
	require.NotContains(t, html, "<img src=x")

	buf.Reset()
	require.NoError(t, limitWarningLines(ViewPage{}).Render(context.Background(), &buf))
	require.Empty(t, buf.String())
}
