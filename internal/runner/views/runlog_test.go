package views

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

func renderLog(t *testing.T, d RunLogData) string {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, RunLogFragment(d).Render(context.Background(), &b))
	return b.String()
}

// Agent output is untrusted: the payloads must come out as text.
func TestRunLogFragment_AgentTextIsEscaped(t *testing.T) {
	payload := "<img src=x onerror=alert(1)>\n<script>alert(1)</script>\n[x](javascript:alert(1))\n</pre><b>x</b>"
	out := renderLog(t, RunLogData{
		TaskID: bson.NewObjectID().Hex(),
		Run:    &model.Run{State: model.RunRunning, Mode: model.ModeAuto, RunnerName: "<i>mac</i>"},
		Log:    &model.RunLog{Text: payload, Total: int64(len(payload))},
	})
	require.NotContains(t, out, "<img src=x")
	require.NotContains(t, out, "<script>alert")
	require.NotContains(t, out, "</pre><b>")
	require.NotContains(t, out, "<i>mac</i>")
	require.Contains(t, out, "&lt;img src=x onerror=alert(1)&gt;")
	require.Contains(t, out, "[x](javascript:alert(1))", "markdown is not rendered: it stays text")
	require.NotContains(t, out, "<a ", "no link is made from agent text")
}

func TestRunLogFragment_StatesAndEmptyLines(t *testing.T) {
	id := bson.NewObjectID().Hex()
	none := renderLog(t, RunLogData{TaskID: id})
	require.Contains(t, none, `id="task-runlog"`, "the placeholder stays so the card appears with the first run")
	require.NotContains(t, none, "t-h", "a task that never ran shows nothing")

	live := renderLog(t, RunLogData{TaskID: id, Run: &model.Run{State: model.RunRunning, Mode: model.ModeAuto}})
	require.Contains(t, live, "no output yet")
	require.Contains(t, live, "t-fresh", "the freshness dot")
	require.NotContains(t, live, "<pre")
	require.NotContains(t, live, "t-empty", "empty = one line: the note is in the header (HERO-292)")
	require.Contains(t, live, "<h2>Log</h2>")
	require.Contains(t, live, "run-changed from:body,", "re-syncs after the live stream reconnects")

	done := renderLog(t, RunLogData{TaskID: id, Run: &model.Run{State: model.RunCleaned, Mode: model.ModeAuto}})
	require.Contains(t, done, "this run sent no output")

	cut := renderLog(t, RunLogData{TaskID: id, Run: &model.Run{State: model.RunRunning}, Log: &model.RunLog{Text: "tail", Total: 99}})
	require.Contains(t, cut, "earlier output not shown")
	whole := renderLog(t, RunLogData{TaskID: id, Run: &model.Run{State: model.RunRunning}, Log: &model.RunLog{Text: "tail", Total: 4}})
	require.NotContains(t, whole, "earlier output")
	require.True(t, strings.Contains(whole, "tail"))
}

// A session the runner hosts writes to its session page, not to the log.
func TestRunLogFragment_HostedSessionPointsToItsPage(t *testing.T) {
	id := bson.NewObjectID()
	page := `href="/runner-sessions/` + id.Hex() + `"`
	ended := &model.Run{ID: id, State: model.RunCleaned, Mode: model.ModeAuto, KeeperSession: true, LeaseEpoch: 1, SessionHigh: 19}
	out := renderLog(t, RunLogData{TaskID: bson.NewObjectID().Hex(), Run: ended})
	require.Contains(t, out, "see its session")
	require.Contains(t, out, page)
	require.NotContains(t, out, "no output")

	live := renderLog(t, RunLogData{Run: &model.Run{ID: id, State: model.RunRunning, KeeperSession: true, LeaseEpoch: 1}})
	require.Contains(t, live, page)
	require.NotContains(t, live, "no output")

	silent := renderLog(t, RunLogData{Run: &model.Run{ID: id, State: model.RunFailed, KeeperSession: true, LeaseEpoch: 1}})
	require.Contains(t, silent, "this run sent no output", "it ended before its agent said anything")

	others := renderLog(t, RunLogData{Run: ended.SeenBy("somebody-else")})
	require.Contains(t, others, "owner only")
	require.NotContains(t, others, page)
}
