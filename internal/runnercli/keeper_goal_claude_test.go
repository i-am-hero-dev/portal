//go:build night

package runnercli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/storage"
)

// writesDown is the installed Claude Code with a log of what it is sent.
const writesDown = `#!/bin/sh
while IFS= read -r line; do
  case "$line" in *'"type":"user"'*) printf 'MESSAGE %s\n' "$line" >> "$AGENT_LOG" ;; esac
  printf '%s\n' "$line"
done | claude "$@"
`

const colourGoal = `# Rules

Use no tools. Answer in one sentence that names the task key and the colour from done_criteria.

# Task data

{"key":"DEMO-1","title":"Colour of the acme logo","done_criteria":[{"id":"S1","text":"The answer names the colour COLOUR"}]}`

// The installed Claude knows its task from the goal alone, and takes a goal
// that changed during its turn in the one turn that follows.
func TestGoal_RealClaude(t *testing.T) {
	if os.Getenv("IAMHERO_KEEPER_CLAUDE") != "1" {
		t.Skip("requires an installed model endpoint and Claude")
	}
	ep, err := LoadHostEndpoint()
	require.NoError(t, err)
	e := startSendEnv(t, writesDown, false, func(e *sendEnv) {
		e.withTask(strings.Replace(colourGoal, "COLOUR", "teal", 1))
		e.tune = func(sc *client.SessionConfig) {
			sc.Env = append(sc.Env, "ANTHROPIC_BASE_URL="+ep.Base, "ANTHROPIC_AUTH_TOKEN="+ep.Key, "CLAUDE_CONFIG_DIR="+filepath.Join(e.dir, "config"))
			sc.ExtraArgs = []string{"--tools", "", "--setting-sources", "", "--strict-mcp-config", "--max-budget-usd", "1"}
			sc.PermissionMode = "default"
		}
	})
	e.want(strings.Replace(colourGoal, "COLOUR", "maroon", 1))
	eventually(t, func() bool { return e.fresh().Hosted.Goal.Version == 1 }, 60*time.Second, 50*time.Millisecond)
	eventually(t, func() bool { return e.messages(goalMessage+" 2") == 1 }, 60*time.Second, 50*time.Millisecond)
	r := e.cleaned()
	require.Equal(t, agent.GoalApplied{Version: 2, Method: agent.GoalByGuidance}, r.Hosted.Goal)
	require.Equal(t, 1, e.messages(goalMessage))
	page, err := e.cmds.Store.(*storage.SessionStore).SessionPage(e.person(), r, service.SessionWindow, nil)
	require.NoError(t, err)
	for i := range page.Rows {
		var ev agent.Event
		if json.Unmarshal([]byte(page.Rows[i].Payload), &ev) == nil && (ev.Kind == agent.EventText || ev.Kind == agent.EventGoal) {
			t.Log(ev.Seq, ev.Kind, ev.Text, ev.Goal)
		}
	}
	require.True(t, e.stored("DEMO-1"), "it names its task without get_task")
	require.True(t, e.stored("teal"))
	require.True(t, e.stored("maroon"))
	require.Zero(t, *r.ExitCode)
}
