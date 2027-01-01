package mcpserver_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	apitokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/orchestrator"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/utc"
)

// loggedRun is a run of the orchestrator that started ago before now and ran a minute.
func loggedRun(now time.Time, ago time.Duration, woke []orchmodel.Reason, res orchestrator.Result) orchestrator.LoggedRun {
	l := orchmodel.NewLog(woke)
	l.Open = false
	l.Tools = []orchmodel.ToolCount{{Tool: "get_task", Count: 3}, {Tool: "assign_task", Count: 1, Errors: 1}}
	l.Steps, l.StepCount = []orchmodel.Step{{Tool: "assign_task", Error: "session not found"}}, 1
	return orchestrator.LoggedRun{Run: orchmodel.Run{RunID: bson.NewObjectID(), At: now.Add(-ago), EndedAt: now.Add(time.Minute - ago), Log: l}, Result: res}
}

// The answer says of each run how it ended, what woke it, what it cost and what was refused,
// and the next page is asked for with what the last one gave.
func TestMCP_OrchestratorRuns(t *testing.T) {
	h, who := settingsRig(t)
	now := utc.Now().Truncate(time.Second)
	first := loggedRun(now, 2*time.Hour, []orchmodel.Reason{{Kind: orchmodel.EventBack, TaskKey: "W-1"}, {Kind: orchmodel.EventBack, TaskKey: "W-2"}, {Kind: orchmodel.EventOn}},
		orchestrator.Result{USD: 0.25, Models: []string{"model-one"}})
	second := loggedRun(now, time.Hour, []orchmodel.Reason{{Kind: orchmodel.EventHeartbeat}}, orchestrator.Result{Failed: "the time is up", USD: 1.5, Models: []string{"model-two"}})
	second.Replaced = "it is a day old"
	since := now.Add(-3 * time.Hour)
	pages := func(from time.Time, before orchestrator.RunCursor, limit int, older bool, page ...orchestrator.LoggedRun) {
		who.EXPECT().RunsSince(mock.Anything, h.project.ID, mock.MatchedBy(func(at time.Time) bool { return at.Sub(from).Abs() < time.Minute }), before, limit).Return(page, older, nil).Once()
	}
	read := func(args map[string]any) (out mcpserver.OrchestratorRunsOut) {
		t.Helper()
		args["project_key"] = "WORK"
		require.NoError(t, json.Unmarshal([]byte(h.must("orchestrator_runs", args)), &out))
		return out
	}

	pages(since, orchestrator.RunCursor{}, 20, false, second, first)
	out := read(map[string]any{"since": since.Format(time.RFC3339)})
	require.Len(t, out.Runs, 2)
	assert.Empty(t, out.NextBefore)
	a, b := out.Runs[1], out.Runs[0]
	assert.Equal(t, first.RunID.Hex(), a.RunID)
	assert.Equal(t, "ended", a.State)
	assert.Equal(t, now.Add(-2*time.Hour).Format(time.RFC3339), a.StartedAt)
	assert.Equal(t, now.Add(time.Minute-2*time.Hour).Format(time.RFC3339), a.EndedAt)
	assert.Equal(t, []string{"came back from review: W-1, W-2", "turned on"}, a.Woke)
	require.NotNil(t, a.CostUSD)
	assert.InDelta(t, 0.25, *a.CostUSD, 1e-9)
	assert.Equal(t, []string{"model-one"}, a.Models)
	assert.Equal(t, []mcpserver.OrchestratorToolCount{{Tool: "get_task", Count: 3}, {Tool: "assign_task", Count: 1, Errors: 1}}, a.Tools)
	assert.Equal(t, "failed", b.State)
	assert.Equal(t, "it is a day old", b.Replaced)
	assert.Empty(t, a.Replaced)
	assert.Equal(t, []string{"heartbeat"}, b.Woke)
	require.NotNil(t, b.CostUSD, "a failed run has its cost too")
	assert.InDelta(t, 1.5, *b.CostUSD, 1e-9)
	assert.Equal(t, []mcpserver.OrchestratorRunError{{Error: "the time is up"}, {Tool: "assign_task", Error: "session not found"}}, b.Errors)

	day := now.Add(-24 * time.Hour)
	pages(day, orchestrator.RunCursor{}, 20, false)
	assert.Empty(t, read(map[string]any{}).Runs, "the last day")

	pages(day, orchestrator.RunCursor{}, 1, true, second)
	next := read(map[string]any{"limit": 1}).NextBefore
	assert.Equal(t, orchestrator.AfterRun(&second.Run).String(), next)
	cursor, ok := orchestrator.ParseRunCursor(next)
	require.True(t, ok)
	pages(day, cursor, 20, false, first)
	assert.Equal(t, first.RunID.Hex(), read(map[string]any{"before": next}).Runs[0].RunID)
	before := now.Add(-90 * time.Minute)
	pages(day, orchestrator.RunCursor{At: before}, 20, false, first)
	read(map[string]any{"before": before.Format(time.RFC3339)}) // a time

	calls := []orchmodel.ToolUse{{At: now, Tool: "get_task"}, {At: now, Tool: "assign_task", Error: "session not found"}}
	who.EXPECT().RunCalls(mock.Anything, h.project.ID, first.RunID, 0, 150).Return(&first, calls, 5, false, nil).Once()
	out = read(map[string]any{"run_id": first.RunID.Hex()})
	require.Len(t, out.Calls, 2)
	assert.Equal(t, "get_task", out.Calls[0].Tool)
	assert.Equal(t, "session not found", out.Calls[1].Error)
	assert.Equal(t, 3, out.MoreCalls)
	assert.True(t, out.Runs[0].Incomplete)

	who.EXPECT().RunCalls(mock.Anything, h.project.ID, mock.Anything, 0, 150).Return(nil, nil, 0, false, orchestrator.ErrNoRun).Once()
	for _, args := range []map[string]any{{"run_id": "x"}, {"run_id": bson.NewObjectID().Hex()}, {"limit": 101}, {"since": "yesterday"}, {"before": "1798388326482_x"}, {"before": "2026"}} {
		args["project_key"] = "WORK"
		h.refused("orchestrator_runs", args)
	}
	h.as = asToken(&apitokenmodel.Token{ID: bson.NewObjectID(), RunID: "r1", Scopes: apitokenmodel.RoleScopes(apitokenmodel.KeyDispatcher)})
	h.refused("orchestrator_runs", map[string]any{"project_key": "WORK"})
}
