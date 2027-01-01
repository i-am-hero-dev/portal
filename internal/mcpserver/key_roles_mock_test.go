package mcpserver_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/orchestrator"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/utc"
)

// settingsRig is a hand rig with an orchestrator of WORK and the key of its project manager.
func settingsRig(t *testing.T) (*handRig, *mocks.Orchestrators) {
	t.Helper()
	h := newHandRig(t)
	h.open = append(h.open, h.openSession("codex-0199-ab", "codex"))
	h.open[0].MCPCallers = []string{"res#7-400-8"}
	h.as = asKeyOf(apitokenKeyManager)
	who := mocks.NewOrchestrators(t)
	h.serve(func(s *mcpserver.Server) { s.WithOrchestrators(who) })
	return h, who
}

// reads has the settings read as they are in set.
func (h *handRig) reads(who *mocks.Orchestrators, set *orchmodel.Settings) {
	who.EXPECT().State(mock.Anything, h.project.ID).Return(&orchestrator.State{Settings: set, Status: orchestrator.Status("waiting")}, nil).Once()
	who.EXPECT().OpenSessions(mock.Anything, h.project.ID).Return([]orchestrator.Session{{ID: "s1", Name: "builder", Machine: "laptop"}, {ID: "s2", Name: "checker"}}, nil).Once()
}

// The change goes to the service as asked, with the session as iamhero knows it; the answer
// shows the settings after it, each open session with its use and the newest change first.
func TestMCP_UpdateOrchestrator_ChangeAndReadBack(t *testing.T) {
	h, who := settingsRig(t)
	set := &orchmodel.Settings{
		On: true, Executors: 4, DailyUSD: 5, Sessions: []string{"s2"}, Reviewers: []string{"s1", "s-gone"},
		Changes: []orchmodel.Change{{At: utc.Now(), What: []string{"on"}}, {At: utc.Now(), By: "work agent", Session: "codex-0199-ab", What: []string{"executors 2 → 4"}}},
	}
	who.EXPECT().Manage(mock.Anything, h.project.ID, mock.MatchedBy(func(p *orchestrator.Patch) bool {
		return *p.Executors == 4 && p.DailyUSD == nil && p.On == nil && p.Session == "codex-0199-ab" && assert.ObjectsAreEqual(
			[]orchestrator.SessionUse{{ID: "s1", Use: orchmodel.UseReviews}, {ID: "s2", Use: orchmodel.UseTasks}, {ID: "s3", Use: ""}}, p.Uses)
	})).Return([]string{"executors 2 → 4"}, nil).Once()
	h.reads(who, set)

	text := h.must("update_orchestrator", map[string]any{
		"project_key": "WORK", "executors": 4, "session_id": "0199-ab",
		"sessions": []map[string]any{{"session_id": "s1", "use": "reviews"}, {"session_id": "s2", "use": "tasks"}, {"session_id": "s3", "use": "none"}},
	})
	assert.Contains(t, text, "wal_append")

	h.reads(who, set)
	var out mcpserver.OrchestratorOut
	require.NoError(t, json.Unmarshal([]byte(h.must("orchestrator_settings", map[string]any{"project_key": "WORK"})), &out))
	assert.True(t, out.On)
	assert.Equal(t, 4, out.Executors)
	assert.InDelta(t, 5, out.DailyUSD, 1e-9)
	assert.Equal(t, []mcpserver.OrchestratorSession{
		{SessionID: "s1", Name: "builder", Machine: "laptop", Use: "reviews"},
		{SessionID: "s2", Name: "checker", Use: "tasks"},
		{SessionID: "s-gone", Use: "reviews", Ended: true},
	}, out.Sessions)
	require.Len(t, out.Changes, 2)
	assert.Equal(t, "codex-0199-ab", out.Changes[0].SessionID)
	assert.Equal(t, "work agent", out.Changes[0].By)
	assert.Equal(t, "a person on the site", out.Changes[1].By)

	who.EXPECT().Manage(mock.Anything, h.project.ID, mock.Anything).Return(nil, nil).Once()
	h.reads(who, set)
	assert.Contains(t, h.must("update_orchestrator", map[string]any{"project_key": "WORK", "executors": 4, "session_id": "codex-0199-ab"}), "Nothing changed")

	who.EXPECT().Manage(mock.Anything, h.project.ID, mock.Anything).Return(nil, errDailyUp).Once()
	assert.Contains(t, h.refused("update_orchestrator", map[string]any{"project_key": "WORK", "daily_usd": 6, "session_id": "codex-0199-ab"}), "can only be lowered here")
	assert.Contains(t, h.refused("update_orchestrator", map[string]any{"project_key": "WORK", "session_id": "codex-0199-ab", "sessions": []map[string]any{{"session_id": "s1", "use": "all"}}}), "use must be tasks, reviews or none")
}

// Every change over MCP has the session it came from: none and one that nobody reported
// change nothing.
func TestMCP_UpdateOrchestrator_NeedsTheSession(t *testing.T) {
	h, _ := settingsRig(t)
	args := map[string]any{"project_key": "WORK", "daily_usd": 3}
	h.refused("update_orchestrator", args)
	for id, want := range map[string]string{"": "pass your own session_id", "  ": "pass your own session_id", "nobody": "does not know session nobody"} {
		args["session_id"] = id
		assert.Contains(t, h.refused("update_orchestrator", args), want, id)
	}
}

// A claude process names itself on the connection, so it changes the settings only in the
// name of a session that a hook reported for that process; the key may differ.
func TestMCP_UpdateOrchestrator_AProcessNamesOnlyItself(t *testing.T) {
	for _, c := range []struct {
		caller, session string
		ok              bool
	}{
		{"manager#7-400-8", "codex-0199-ab", false},
		{"manager#7-401-9", "s-codex", false}, // another process of the computer
		{"res#7-401-9", "s-codex", false},
		{"manager#7-400-8", "s-codex", true},
		{"manager", "s-codex", true}, // a key added by hand names no process
	} {
		t.Run(strings.ReplaceAll(c.caller+" "+c.session, "#", " "), func(t *testing.T) {
			h, who := settingsRig(t)
			h.caller.ID = c.caller
			args := map[string]any{"project_key": "WORK", "executors": 3, "session_id": c.session}
			if !c.ok {
				assert.Contains(t, h.refused("update_orchestrator", args), "is yours")
				return
			}
			who.EXPECT().Manage(mock.Anything, mock.Anything, mock.MatchedBy(func(p *orchestrator.Patch) bool { return p.Session == c.session })).Return(nil, nil).Once()
			h.reads(who, &orchmodel.Settings{})
			h.must("update_orchestrator", args)
		})
	}
}
