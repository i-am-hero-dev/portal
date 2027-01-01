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
	assert.Contains(t, buf.String(), `hx-trigger="poll-30s from:body"`, "the first session appears without a reload")
	assert.NotContains(t, buf.String(), "Agent sessions")
}

// A row says the session's name, and only one that is worked in has a mark.
func TestSessions_NameAndState(t *testing.T) {
	known := func(id, name string, e model.Estimate, s model.LivenessState) views.AllSessionRow {
		return views.AllSessionRow{SessionRow: model.SessionRow{Session: model.Session{SessionID: id, Name: name}, Estimate: e, State: s}}
	}
	v := views.SessionsView{
		ProjectID: "abc",
		Sessions:  []model.ProjectSession{{SessionID: "aaaaaaaa-1"}, {SessionID: "bbbbbbbb-2"}, {SessionID: "cccccccc-3"}, {SessionID: "dddddddd-4"}},
		Known: map[string]views.AllSessionRow{
			"aaaaaaaa-1": known("aaaaaaaa-1", "Paint <b>the</b> fence", model.EstimateActive, model.LivenessActive),
			"bbbbbbbb-2": known("bbbbbbbb-2", "Old one", model.EstimateOffline, model.LivenessIdle),
			"dddddddd-4": known("dddddddd-4", "Quiet", model.EstimateIdle, model.LivenessPaused),
		},
	}
	var buf bytes.Buffer
	require.NoError(t, views.Sessions(v).Render(context.Background(), &buf))
	html := buf.String()
	assert.Contains(t, html, "Paint &lt;b&gt;the&lt;/b&gt; fence</span>")
	assert.Contains(t, html, ">Old one</span>")
	assert.Contains(t, html, `>cccccccc</span>`, "a session without a name keeps its id")
	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte("state: ")))
	assert.Contains(t, html, `hx-get="/projects/abc/agent-sessions"`)
}
