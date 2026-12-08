package views_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/views"
)

// Machine and branch come from hook payloads (agent-written): escaped.
func TestSessions_EscapesHookData(t *testing.T) {
	var buf bytes.Buffer
	v := views.SessionsView{ProjectID: "abc", ProjectKey: "HERO", Sessions: []model.ProjectSession{{
		SessionID: "<script>x</script>", Machine: "<img src=x onerror=alert(1)>", Branch: "[x](javascript:alert(1))",
		Events: 3, TaskKey: "HERO-1",
	}}}
	require.NoError(t, views.Sessions(v).Render(context.Background(), &buf))
	html := buf.String()
	assert.NotContains(t, html, "<img src=x")
	assert.NotContains(t, html, "<script>")
	assert.NotContains(t, html, `href="javascript:`)
	assert.Contains(t, html, `href="/t/HERO-1"`)
	assert.NotContains(t, html, "attach", "sessions are not attached by hand")
}

// No sessions: the panel is not rendered (Empty states rule).
func TestSessions_EmptyRendersNothingVisible(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, views.Sessions(views.SessionsView{ProjectID: "abc"}).Render(context.Background(), &buf))
	assert.Contains(t, buf.String(), "hidden")
	assert.NotContains(t, buf.String(), "Agent sessions")
}
