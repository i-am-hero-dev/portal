//go:build night

package runnercli

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/testfiles"
)

// The real Claude Code of a run, a model that follows a script and never calls again by
// itself, and a hub that records what reaches it. Needs the image of the agents, which
// only a machine with a runner has: elsewhere it is skipped.
func TestLostCall_IsMadeBeforeTheTurnEnds(t *testing.T) {
	t.Parallel()
	dockertool.SkipIfUnavailable(t)
	if exec.CommandContext(t.Context(), "docker", "image", "inspect", AgentImage).Run() != nil { //nolint:gosec // a constant
		t.Skip("the image " + AgentImage + " is not on this machine")
	}
	testfiles.Reads(t, "testdata/lostcall/turn.mjs")
	dir := t.TempDir()
	_, err := lostCallSettings(dir)
	require.NoError(t, err)
	turn, err := filepath.Abs("testdata/lostcall")
	require.NoError(t, err)

	type call struct {
		Tool  string         `json:"tool"`
		Input map[string]any `json:"input"`
	}
	type step struct {
		Tool   string         `json:"tool,omitempty"`
		Input  map[string]any `json:"input"`
		Beside []call         `json:"beside,omitempty"` // in the same answer
		Text   string         `json:"text,omitempty"`
	}
	const bare, full = "update_task", "mcp__iamhero__update_task"
	none := map[string]any{}
	closes, no := map[string]any{"task_key": "DEMO-1", "status": "done"}, map[string]any{"task_key": "DEMO-1", "status": "refuse me"}
	renames, other := map[string]any{"task_key": "DEMO-1", "title": "new"}, map[string]any{"task_key": "DEMO-2", "status": "done"}
	reads := map[string]any{"task_key": "DEMO-1"}
	ends := step{Text: "done <state>first</state>"}
	again := step{Text: "done <state>second</state>"}
	for name, c := range map[string]struct {
		script []step
		hub    []call // what reached it, in this order
		asked  int
		result string
	}{
		"without input":                      {[]step{{Tool: bare, Input: none}, ends, {Tool: full, Input: closes}, again}, []call{{bare, closes}}, 1, again.Text},
		"with its input":                     {[]step{{Tool: bare, Input: closes}, ends, {Tool: full, Input: closes}, again}, []call{{bare, closes}}, 1, again.Text},
		"a placeholder":                      {[]step{{Tool: "get_task_placeholder", Input: none}, ends, {Tool: "mcp__iamhero__get_task", Input: reads}, again}, []call{{"get_task", reads}}, 1, again.Text},
		"guide":                              {[]step{{Tool: "guide", Input: none}, ends, {Tool: "mcp__iamhero__guide", Input: none}, again}, []call{{"guide", none}}, 1, again.Text},
		"the model was faster":               {[]step{{Tool: bare, Input: closes}, {Tool: full, Input: closes}, ends}, []call{{bare, closes}}, 0, ends.Text},
		"the hub said no":                    {[]step{{Tool: full, Input: no}, ends}, []call{{bare, no}}, 0, ends.Text},
		"not needed any more":                {[]step{{Tool: bare, Input: none}, ends, again}, []call{}, 1, again.Text},
		"nothing was refused":                {[]step{{Tool: full, Input: closes}, ends}, []call{{bare, closes}}, 0, ends.Text},
		"another change of the task came":    {[]step{{Tool: bare, Input: closes}, {Tool: full, Input: renames}, ends, {Tool: full, Input: closes}, again}, []call{{bare, renames}, {bare, closes}}, 1, again.Text},
		"another change in the same answer":  {[]step{{Tool: bare, Input: closes, Beside: []call{{full, renames}}}, ends, {Tool: full, Input: closes}, again}, []call{{bare, renames}, {bare, closes}}, 1, again.Text},
		"another change first in the answer": {[]step{{Tool: full, Input: renames, Beside: []call{{bare, closes}}}, ends, {Tool: full, Input: closes}, again}, []call{{bare, renames}, {bare, closes}}, 1, again.Text},
		"the same call in the same answer":   {[]step{{Tool: bare, Input: closes, Beside: []call{{full, closes}}}, ends}, []call{{bare, closes}}, 0, ends.Text},
		"without input, another task came":   {[]step{{Tool: bare, Input: none}, {Tool: full, Input: other}, ends, {Tool: full, Input: closes}, again}, []call{{bare, other}, {bare, closes}}, 1, again.Text},
		"without input, all was made":        {[]step{{Tool: bare, Input: none}, {Tool: full, Input: closes}, ends, again}, []call{{bare, closes}}, 1, again.Text},
	} {
		t.Run(name, func(t *testing.T) {
			script, err := json.Marshal(c.script)
			require.NoError(t, err)
			ctx, stop := context.WithTimeout(t.Context(), 2*time.Minute)
			defer stop()
			cmd := exec.CommandContext(ctx, "docker", "run", "--rm", "--network", "none", "-v", dir+":"+dir+":ro", "-v", turn+":/turn:ro", "--entrypoint", "node", AgentImage, "/turn/turn.mjs", filepath.Join(dir, "run-settings.json"), string(script)) //nolint:gosec // made above
			out, err := cmd.Output()
			require.NoError(t, err, string(out))
			var got struct {
				Code, Asked int
				Hub         []call
				Result      string
			}
			require.NoError(t, json.Unmarshal(out, &got), string(out))
			require.Zero(t, got.Code, string(out))
			require.Equal(t, c.asked, got.Asked, string(out))
			require.Equal(t, c.result, got.Result)
			require.Equal(t, c.hub, got.Hub, string(out))
		})
	}
}
