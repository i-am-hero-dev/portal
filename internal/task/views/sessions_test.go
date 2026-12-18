package views_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/markdown"
)

const (
	payloadImg    = `<img src=x onerror=alert(1)>`
	payloadScript = `<script>alert(1)</script>`
	payloadLink   = `[x](javascript:alert(1))`
)

func mdRender(s string) string {
	out, err := markdown.RenderToHTML(s)
	if err != nil {
		return ""
	}
	return string(out)
}

func turnsPage(turns ...model.Turn) *model.TurnsPage {
	return &model.TurnsPage{
		Session: model.SessionSummary{SessionID: "s1", Cwd: "/repo"},
		Turns:   turns, Total: len(turns),
	}
}

func renderTurns(t *testing.T, page *model.TurnsPage) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, views.TurnList(views.BuildTurns("6b0816f6316db6ccd89f9d04", page, false, mdRender)).Render(context.Background(), &buf))
	return buf.String()
}

// Prompts, answers and tool parameters are written by people and agents:
// none of it may come out as live markup.
func TestTurnList_AgentTextIsNeverLiveMarkup(t *testing.T) {
	at := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	evil := payloadImg + "\n\n" + payloadScript + "\n\n" + payloadLink
	html := renderTurns(t, turnsPage(
		model.Turn{At: at, Role: model.RoleUser, Text: evil},
		model.Turn{At: at, Role: model.RoleAssistant, Text: evil},
		model.Turn{At: at, Role: model.RoleTool, Tool: "Bash" + payloadScript, Input: `{"command":"` + payloadImg + `"}`},
		model.Turn{At: at, Role: model.RoleTool, Tool: "Write", Input: `{"file_path":"` + payloadImg + `"}`},
	))
	for _, live := range []string{"<img", "<script", `href="javascript`, "onerror=alert(1)>"} {
		assert.NotContains(t, html, live)
	}
	assert.Contains(t, html, "&lt;img", "the payload is shown as text")
}

func TestTurnList_FallsBackToEscapedTextWhenMarkdownFails(t *testing.T) {
	at := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	v := views.BuildTurns("6b0816f6316db6ccd89f9d04", turnsPage(model.Turn{At: at, Role: model.RoleUser, Text: payloadImg}), false, func(string) string { return "" })
	var buf bytes.Buffer
	require.NoError(t, views.TurnList(v).Render(context.Background(), &buf))
	assert.NotContains(t, buf.String(), "<img")
	assert.Contains(t, buf.String(), "&lt;img")
}

func TestBuildTurns_ToolLineUsesTheFeedSummarizer(t *testing.T) {
	at := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	v := views.BuildTurns("t1", turnsPage(
		model.Turn{At: at, Role: model.RoleTool, Tool: "Bash", Input: `{"command":"go test ./...\nsecond line"}`},
		model.Turn{At: at, Role: model.RoleTool, Tool: "Read", Input: `{"file_path":"/repo/internal/x.go"}`},
		model.Turn{At: at, Role: model.RoleTool, Tool: "mcp__iamhero__claim_task", Input: `{"task_key":"HERO-35"}`},
		model.Turn{At: at, Role: model.RoleTool, Tool: "Write", Input: `{"file_path":"/repo/a.go","content":"cut at the c`},
	), false, mdRender)
	require.Len(t, v.Rows, 4)
	assert.Equal(t, "go test ./...", v.Rows[0].Summary)
	assert.Equal(t, "internal/x.go", v.Rows[1].Summary, "relative to the session cwd")
	assert.Equal(t, "claim_task", v.Rows[2].Tool)
	assert.Equal(t, "HERO-35", v.Rows[2].Summary)
	assert.Empty(t, v.Rows[3].Summary, "input cut at the cap is not JSON: tool name only")
}

func TestBuildTurns_PagingAndToggleLinks(t *testing.T) {
	page := turnsPage(model.Turn{At: time.Now(), Role: model.RoleUser, Text: "x"})
	page.Next = 50
	v := views.BuildTurns("t1", page, false, mdRender)
	assert.Equal(t, "/tasks/t1/sessions/s1/turns?offset=50", v.NextURL)
	assert.Equal(t, "/tasks/t1/sessions/s1/turns?whole=1", v.ToggleURL)
	v = views.BuildTurns("t1", page, true, mdRender)
	assert.Equal(t, "/tasks/t1/sessions/s1/turns?offset=50&whole=1", v.NextURL)
	assert.Equal(t, "/tasks/t1/sessions/s1/turns", v.ToggleURL)
}

func TestBuildSessions_Row(t *testing.T) {
	start := time.Date(2026, 11, 26, 14, 2, 0, 0, time.UTC)
	rows := views.BuildSessions("t1", []model.SessionSummary{{
		SessionID: "s1", Machine: "Studio", StartedAt: start, LastAt: start.Add(23 * time.Minute),
		Turns: 12, TotalTurns: 340, State: model.LivenessIdle,
	}}, start.Add(2*time.Hour))
	require.Len(t, rows, 1)
	r := rows[0]
	assert.Equal(t, "Nov 26 14:02", r.Started)
	assert.Equal(t, "23m", r.Duration)
	assert.Equal(t, "12 of 340 turns", r.Turns)
	assert.Equal(t, "○", r.Glyph)
}
