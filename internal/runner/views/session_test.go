package views

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

func TestSessionPage(t *testing.T) {
	attack := `<img src=x onerror=alert(1)><script>alert(1)</script>[x](javascript:alert(1))`
	price := 1.25
	r := &model.Run{ID: bson.NewObjectID(), TaskKey: "DEMO-42", Title: attack, RunnerName: attack, State: model.RunRunning, SessionID: attack, Steps: []model.RunStep{{Name: "agent", CostUSD: &price}, {Name: "review"}}}
	raw, err := json.Marshal(agent.Event{Kind: agent.EventText, Text: attack, Raw: json.RawMessage(`{"token":"private-raw"}`)})
	require.NoError(t, err)
	rows := []model.SessionEvent{{Seq: 1, Payload: string(raw)}, {Seq: 2, Truncated: true, Payload: "private-cut"}, {Seq: 3, Payload: "private-invalid"}}
	data := StoredSession(r, rows, agent.Capabilities{Keep: true}, true)
	var buf bytes.Buffer
	require.NoError(t, SessionPage(data).Render(context.Background(), &buf))
	out := buf.String()
	require.Contains(t, out, "&lt;img")
	require.Contains(t, out, "&lt;script&gt;")
	for _, s := range []string{"<img src=x", "<script>alert", `href="javascript:`, "private-raw", "private-cut", "private-invalid"} {
		require.NotContains(t, out, s)
	}
	for _, s := range []string{"runner offline", "running", "≥ $1.2500", "keeper", "Event cut", "Event unavailable"} {
		require.Contains(t, out, s)
	}
	require.Equal(t, 1, strings.Count(out, "<h1"))
}

func TestSessionLinks(t *testing.T) {
	for _, state := range []string{model.RunCleaned, model.RunOffline} {
		r := &model.Run{ID: bson.NewObjectID(), State: state, LeaseEpoch: 1, TaskKey: "DEMO-42"}
		var out bytes.Buffer
		require.NoError(t, RunsFragment(RunsData{Runs: []*model.Run{r}, Now: time.Now()}).Render(context.Background(), &out))
		require.Contains(t, out.String(), `aria-label="Open session for DEMO-42">Session</a>`)
		require.Contains(t, out.String(), `href="/runner-sessions/`+r.ID.Hex()+`" hx-boost="false"`)
	}
}

func TestSessionPanelPreview(t *testing.T) {
	when := time.Date(2026, 12, 20, 15, 31, 1, 0, time.UTC)
	raw, err := json.Marshal(agent.Event{Time: when, Kind: agent.EventToolResult, Tool: &agent.ToolCall{Name: "Shell", Output: strings.Repeat("line\n", 120) + "<img src=x onerror=alert(1)>" + strings.Repeat("界", 10000) + "hidden end"}})
	require.NoError(t, err)
	rows := make([]model.SessionEvent, 50)
	for i := range rows {
		rows[i] = model.SessionEvent{Seq: int64(i + 1), Payload: string(raw)}
	}
	d := StoredSession(&model.Run{State: model.RunRunning}, rows, agent.Capabilities{}, true)
	d.LastSeen = when
	require.True(t, d.Events[0].Long)
	var buf bytes.Buffer
	require.NoError(t, SessionPanel(d).Render(context.Background(), &buf))
	out := buf.String()
	require.Less(t, len(out), 500000)
	for _, s := range []string{"<details", "<strong> · Shell</strong>", "shortened to 2,000", "last known: running", "last seen 20 Dec 15:31 UTC", `datetime="2026-12-20T15:31:01Z"`, `title="2026-12-20 15:31:01 UTC"`, "&lt;img", "t-fresh"} {
		require.Contains(t, out, s)
	}
	for _, s := range []string{"hidden end", "<img", "t-c-teal", "�"} {
		require.NotContains(t, out, s)
	}
}

// The library calls a request closed also when only the connection broke.
func TestSessionEvents_ALostAgentDoesNotCloseItsRequest(t *testing.T) {
	raw, err := json.Marshal(agent.Event{Kind: agent.EventIntervention, Text: "the kept agent could not be taken over while the turn waited for a decision on Bash (req-1)" + requestClosed})
	require.NoError(t, err)
	d := StoredSession(&model.Run{State: model.RunRunning}, []model.SessionEvent{{Seq: 1, Payload: string(raw)}}, agent.Capabilities{}, false)
	require.Contains(t, d.Events[0].Text, "waited for a decision on Bash (req-1)")
	require.NotContains(t, d.Events[0].Text, "closed")
}

// The total of all turns is shown, not only of those in the visible events.
func TestSessionCost_CountsTurnsBeyondThePage(t *testing.T) {
	r := &model.Run{State: model.RunCleaned, SessionHigh: 80, Hosted: model.HostedState{CostUSD: 1.5, CostWhole: true}}
	require.Equal(t, "$1.5000", sessionCost(r, 0.25, 50))
	r.Hosted = model.HostedState{CostUSD: 0.13}
	require.Equal(t, "≥ $0.1300", sessionCost(r, 0.13, 50), "the session began before the hub summed prices")
	require.Equal(t, "$0.4300 · from the last 2 events", sessionCost(r, 0.43, 2), "the events still hold more")
	r.Hosted.CostUSD = 0
	require.Equal(t, "$0.2500 · from the last 50 events", sessionCost(r, 0.25, 50), "turns from before the total was kept")
}
