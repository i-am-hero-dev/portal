package views

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/a-h/templ"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
)

var liveNow = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

func renderToString(t *testing.T, c templ.Component) string {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, c.Render(context.Background(), &b))
	return b.String()
}

func TestBuildLiveness_Text(t *testing.T) {
	tests := []struct {
		name string
		l    model.Liveness
		want string
	}{
		{
			"active",
			model.Liveness{State: model.LivenessActive, LastEventAt: liveNow.Add(-2 * time.Minute), LastTool: "Bash", Machine: "Studio", Sessions: 1},
			"agent active 2 min ago · Bash · Studio",
		},
		{
			"active just now, mcp tool shortened",
			model.Liveness{State: model.LivenessActive, LastEventAt: liveNow.Add(-5 * time.Second), LastTool: "mcp__iamhero__claim_task", Sessions: 1},
			"agent active just now · claim_task",
		},
		{
			"paused",
			model.Liveness{State: model.LivenessPaused, LastEventAt: liveNow.Add(-23 * time.Minute), LastTool: "Bash", Sessions: 1},
			"paused 23 min · Bash",
		},
		{
			"idle",
			model.Liveness{State: model.LivenessIdle, LastEventAt: liveNow.Add(-3 * time.Hour), LastTool: "Bash", Machine: "mac", Sessions: 1},
			"nobody working · last 3 h ago",
		},
		{
			"idle days",
			model.Liveness{State: model.LivenessIdle, LastEventAt: liveNow.Add(-72 * time.Hour), Sessions: 1},
			"nobody working · last 3 d ago",
		},
		{
			"several sessions",
			model.Liveness{State: model.LivenessActive, LastEventAt: liveNow.Add(-time.Minute), Sessions: 3},
			"agent active 1 min ago · 3 sessions",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, BuildLiveness(tc.l, liveNow).Text)
		})
	}
	assert.Equal(t, "●", BuildLiveness(model.Liveness{State: model.LivenessActive, LastEventAt: liveNow}, liveNow).Glyph)
	assert.Equal(t, "◐", BuildLiveness(model.Liveness{State: model.LivenessPaused, LastEventAt: liveNow}, liveNow).Glyph)
	assert.Equal(t, "○", BuildLiveness(model.Liveness{State: model.LivenessIdle, LastEventAt: liveNow}, liveNow).Glyph)
}

// Tool and machine are written by the agent's host: they must come out
// escaped in the line, the row mark and its tooltip.
func TestLiveness_EscapesAgentText(t *testing.T) {
	const evil = "<img src=x onerror=alert(1)>"
	v := BuildLiveness(model.Liveness{State: model.LivenessActive, LastEventAt: liveNow, LastTool: evil, Machine: evil, Sessions: 1}, liveNow)
	for name, c := range map[string]templ.Component{
		"line": LiveLine(v), "mark": LiveMark(v), "fragment": LiveFragment("1", &v),
	} {
		out := renderToString(t, c)
		assert.NotContains(t, out, "<img", name)
		assert.Contains(t, out, "&lt;img", name)
	}
}

func TestLiveFragment_PushesAndDecaysOnlyWhileAlive(t *testing.T) {
	active := BuildLiveness(model.Liveness{State: model.LivenessActive, LastEventAt: liveNow}, liveNow)
	paused := BuildLiveness(model.Liveness{State: model.LivenessPaused, LastEventAt: liveNow.Add(-20 * time.Minute)}, liveNow)
	idle := BuildLiveness(model.Liveness{State: model.LivenessIdle, LastEventAt: liveNow.Add(-5 * time.Hour)}, liveNow)

	for _, v := range []LivenessView{active, paused, idle} {
		out := renderToString(t, LiveFragment("65f1a2b3c4d5e6f708192a3b", &v))
		assert.Contains(t, out, "agent-activity-65f1a2b3c4d5e6f708192a3b from:body", "push, not polling")
		assert.Contains(t, out, "fresh-refresh", "the dot refreshes the card")
		assert.Contains(t, out, `class="t-fresh"`, "freshness dot")
		assert.NotContains(t, out, "every 30s")
	}
	// Active and paused decay with time, so they re-check every 5 minutes.
	assert.Contains(t, renderToString(t, LiveFragment("1", &active)), `every 5m"`)
	assert.Contains(t, renderToString(t, LiveFragment("1", &paused)), `every 5m"`)
	assert.NotContains(t, renderToString(t, LiveFragment("1", &idle)), `every 5m"`)
	none := renderToString(t, LiveFragment("1", nil))
	assert.Contains(t, none, "agent-activity-1 from:body", "an empty line wakes up on the first agent event")
	assert.NotContains(t, none, "t-fresh")
	assert.NotContains(t, none, "agent</span>", "no session ever: nothing rendered")
}

// The Agent tab shows hook events escaped, merges them into the heartbeat,
// and renders nothing of an empty feed.
func TestAgentPane_Activity(t *testing.T) {
	const evil = "<img src=x onerror=alert(1)>"
	l := model.Liveness{State: model.LivenessActive, LastEventAt: liveNow.Add(-time.Minute), LastTool: "Bash", Sessions: 1}
	feed := model.Feed{
		Recent: []model.Activity{
			{At: liveNow.Add(-time.Minute), Hook: "PostToolUse", Tool: "Bash", Summary: evil},
			{At: liveNow.Add(-10 * time.Minute), Hook: "PostToolUse", Tool: evil, Summary: "x"},
		},
		Prompt: &model.Activity{At: liveNow.Add(-30 * time.Minute), Tool: "prompt", Summary: evil},
		Beats:  []time.Time{liveNow.Add(-time.Minute), liveNow.Add(-10 * time.Minute)},
	}
	var p AgentPane // never claimed: events alone still fill the strip
	p.AddActivity(&l, feed, liveNow)

	require.NotNil(t, p.Now)
	assert.Equal(t, "Bash", p.Now.Tool)
	require.Len(t, p.Feed, 2)
	assert.Equal(t, 2, countTrue(p.Slots))
	assert.Equal(t, "11:59:00 · 1m ago", p.LastBeat)

	out := renderToString(t, TaskSheet(SheetData{TaskID: "1", Tab: "agent", Agent: p}))
	assert.NotContains(t, out, "<img")
	assert.Contains(t, out, "&lt;img")
	assert.Contains(t, out, "agent active 1 min ago")
	assert.NotContains(t, out, "not claimed by an agent", "events exist")

	empty := renderToString(t, TaskSheet(SheetData{TaskID: "1", Tab: "agent"}))
	assert.Contains(t, empty, "not claimed by an agent")
	assert.NotContains(t, empty, "Events")
	assert.NotContains(t, empty, "Heartbeat")
}

func TestAddActivity_KeepsLaterClaimBeat(t *testing.T) {
	p := AgentPane{beatAt: liveNow.Add(-time.Minute)}
	p.AddActivity(nil, model.Feed{Beats: []time.Time{liveNow.Add(-30 * time.Minute)}}, liveNow)
	assert.Equal(t, "11:59:00 · 1m ago", p.LastBeat, "an older event does not replace a newer claim beat")
}

// A working agent whose session has no channel says so; an idle one does
// not (nothing runs that could miss a comment).
func TestLiveLine_NoChannel(t *testing.T) {
	l := model.Liveness{State: model.LivenessActive, LastEventAt: liveNow.Add(-time.Minute), Sessions: 1, NoChannel: true}
	html := renderToString(t, LiveLine(BuildLiveness(l, liveNow)))
	assert.Contains(t, html, ">no channel<")
	assert.Contains(t, html, "will not get your comments")

	frag := renderToString(t, LiveFragment("1", new(BuildLiveness(l, liveNow))))
	assert.Contains(t, frag, "<p class=\"px-3 py-1 text-muted-foreground border-b border-border [overflow-wrap:anywhere]\">No live iamhero channel", "the reason is visible text on the task page, not only a tooltip")

	l.State = model.LivenessIdle
	assert.NotContains(t, renderToString(t, LiveLine(BuildLiveness(l, liveNow))), "no channel")

	l.State, l.NoChannel = model.LivenessActive, false
	assert.NotContains(t, renderToString(t, LiveLine(BuildLiveness(l, liveNow))), "no channel")
}

// The Agent line names the session working on the task, cut when long.
func TestBuildLiveness_SessionName(t *testing.T) {
	now := liveNow
	v := BuildLiveness(model.Liveness{State: model.LivenessActive, LastEventAt: now, Machine: "Studio", Name: "Fix login"}, now)
	assert.Contains(t, v.Text, "Studio · Fix login")
	v = BuildLiveness(model.Liveness{State: model.LivenessActive, LastEventAt: now, Name: strings.Repeat("x", 100)}, now)
	assert.Contains(t, v.Text, strings.Repeat("x", 59)+"…")
	v = BuildLiveness(model.Liveness{State: model.LivenessIdle, LastEventAt: now, Name: "Fix login"}, now)
	assert.NotContains(t, v.Text, "Fix login", "an idle line names nobody")
}

// An agent whose open session the runner cannot reach: the reason, escaped,
// instead of the advice to restart it.
func TestLiveLine_UnreachableShowsTheReason(t *testing.T) {
	v := BuildLiveness(model.Liveness{State: model.LivenessActive, LastEventAt: liveNow, NoChannel: true, Problem: "its thread <b>is gone</b>"}, liveNow)
	html := renderToString(t, LiveFragment("1", &v))
	assert.Contains(t, html, "This agent will not get your comments now: its thread &lt;b&gt;is gone&lt;/b&gt;.")
	assert.Contains(t, html, ">not reachable</span>")
	assert.NotContains(t, html, "until its session is restarted")
}
