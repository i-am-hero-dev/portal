package views_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/a-h/templ"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/views"
)

const dotTaskID = "6b0816f6316db6ccd89f9d04"

func renderComponent(t *testing.T, c templ.Component) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, c.Render(context.Background(), &buf))
	return buf.String()
}

// assertDot checks the shared freshness dot (components.FreshDot): a
// button with an accessible name that points at the card to refresh.
func assertDot(t *testing.T, html, target string) {
	t.Helper()
	assert.Contains(t, html, `class="t-fresh"`)
	assert.Contains(t, html, `aria-label="Refresh this card"`)
	assert.Contains(t, html, `data-fresh-target="`+target+`"`)
}

// The liveness line only exists for a task with agent data; it carries
// the dot and listens for the push events and the dot's click.
func TestLiveFragment_DotOnlyWithAgentData(t *testing.T) {
	with := renderComponent(t, views.LiveFragment(dotTaskID, &views.LivenessView{State: "active", Glyph: "●", Text: "agent active just now"}))
	assertDot(t, with, "#task-live")
	assert.Contains(t, with, "fresh-refresh")
	assert.Contains(t, with, "agent-activity-"+dotTaskID+" from:body")

	without := renderComponent(t, views.LiveFragment(dotTaskID, nil))
	assert.NotContains(t, without, "t-fresh")
}

// The Agent tab shows the dot in its header (its fragment re-fetches
// on fresh-refresh); the Sessions tab only exists with sessions.
func TestTaskSheet_AgentAndSessionsDots(t *testing.T) {
	agent := renderComponent(t, views.TaskSheet(views.SheetData{
		TaskID: dotTaskID, Tab: "agent",
		Agent: views.AgentPane{
			Claimed: true, Active: true, Who: "claude", IsAgent: true,
			Live: &views.LivenessView{State: "active", Glyph: "●", Text: "agent active just now"},
		},
	}))
	assertDot(t, agent, "#task-sheet")
	assert.Contains(t, agent, `id="fresh-tip-agent"`)
	assert.Contains(t, agent, "fresh-refresh")
	assert.Contains(t, agent, "agent-activity-"+dotTaskID+" from:body")

	sessions := renderComponent(t, views.TaskSheet(views.SheetData{
		TaskID: dotTaskID, Tab: "sessions",
		Sessions: []views.SessionRow{{SessionID: "s1", TaskID: dotTaskID, Machine: "mac", State: "idle", Glyph: "○"}},
	}))
	assertDot(t, sessions, "#task-sheet")
	assert.Contains(t, sessions, `id="fresh-tip-sessions"`)

	// No sessions: no Sessions tab, and the Activity tab carries
	// only the log's own dot, not the agent or sessions ones.
	activity := renderComponent(t, views.TaskSheet(views.SheetData{TaskID: dotTaskID, Tab: "activity"}))
	assert.NotContains(t, activity, `id="stab-sessions"`)
	assert.NotContains(t, activity, `fresh-tip-sessions`)
	assert.NotContains(t, activity, `fresh-tip-agent`)
	assertDot(t, activity, "#task-log")
}

func TestReportCard_DotOnlyWithReport(t *testing.T) {
	with := renderComponent(t, views.ReportCard(views.ReportsData{TaskID: dotTaskID, Latest: &views.ReportView{Summary: "done", State: "done"}}))
	assertDot(t, with, "#task-report")
	assert.Contains(t, with, "fresh-refresh")

	without := renderComponent(t, views.ReportCard(views.ReportsData{TaskID: dotTaskID}))
	assert.NotContains(t, without, "t-fresh")
}
