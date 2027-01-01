//go:build night

package runnercli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

func TestJudge_PushOfTheTasksOwnBranch(t *testing.T) {
	t.Parallel()
	const yes = `{"decision":"allow","reason":"the model said so"}`
	for name, tt := range map[string]struct {
		command, origin, file, cwd string
		want, reason               string
		model                      bool // left to the model
	}{
		"own branch":         {command: "git push origin refs/heads/hero/DEMO-1:refs/heads/hero/DEMO-1", want: model.Allow, reason: "own branch"},
		"with upstream":      {command: "git push -u origin refs/heads/hero/DEMO-1:refs/heads/hero/DEMO-1", want: model.Allow, reason: "own branch"},
		"in a subfolder":     {command: "git push origin refs/heads/hero/DEMO-1:refs/heads/hero/DEMO-1", cwd: "sub", want: model.Allow, reason: "own branch"},
		"changes CI":         {command: "git push origin refs/heads/hero/DEMO-1:refs/heads/hero/DEMO-1", file: ".github/x.yml", want: judgeAsk, reason: ".github/x.yml"},
		"another repo":       {command: "git push origin refs/heads/hero/DEMO-1:refs/heads/hero/DEMO-1", origin: "git@github.com:mallory/portal.git", want: judgeAsk, reason: "origin"},
		"another host":       {command: "git push origin refs/heads/hero/DEMO-1:refs/heads/hero/DEMO-1", origin: "https://example.com/alice/portal.git", want: judgeAsk, reason: "origin"},
		"nobody knows where": {command: "git push origin refs/heads/hero/DEMO-1:refs/heads/hero/DEMO-1", cwd: "none", model: true},
		"it says where":      {command: "git -C DIR push origin refs/heads/hero/DEMO-1:refs/heads/hero/DEMO-1", cwd: "none", want: model.Allow, reason: "own branch"},
		"it says elsewhere":  {command: "git -C DIR/../other push origin hero/DEMO-1", model: true},
		"a short name":       {command: "git push origin hero/DEMO-1", want: model.Deny, reason: "push origin refs/heads/hero/DEMO-1:refs/heads/hero/DEMO-1"},
		"short and nowhere":  {command: "git push -u origin hero/DEMO-1", cwd: "none", want: model.Deny, reason: "run exactly this instead: git -C /"},
		"another branch":     {command: "git push origin hero/DEMO-2", model: true},
		"main":               {command: "git push origin main", model: true},
		"onto main":          {command: "git push origin hero/DEMO-1:main", model: true},
		"forced":             {command: "git push --force origin hero/DEMO-1", model: true},
		"forced by a plus":   {command: "git push origin +hero/DEMO-1", model: true},
		"another remote":     {command: "git push evil hero/DEMO-1", model: true},
		"two branches":       {command: "git push origin hero/DEMO-1 main", model: true},
		"a chain":            {command: "git push origin hero/DEMO-1 && rm -rf x", model: true},
		"a second line":      {command: "git push origin hero/DEMO-1\nrm -rf x", model: true},
		"a substitution":     {command: "git push origin hero/DEMO-1$(id)", model: true},
		"from another repo":  {command: "git push origin hero/DEMO-1", cwd: "../other", model: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := gitRepo(t)
			if tt.origin != "" {
				run(t, dir, "remote", "set-url", "origin", tt.origin)
			}
			run(t, dir, "checkout", "-q", "-b", "hero/DEMO-1")
			file := tt.file
			if file == "" {
				file = "sub/work.txt"
			}
			(&copyEnv{t: t}).writes(dir, file, "x")
			raw, err := json.Marshal(map[string]string{"command": tt.command, "description": "push"})
			require.NoError(t, err)
			asked := false
			base := run(t, dir, "rev-parse", "main")
			j := judge{DefaultTip: func(context.Context, string) (string, error) { return base, nil }, Ask: func(context.Context, string, string, string) (string, error) { asked = true; return yes, nil }}
			c := &judgeCase{Tool: "Bash", Input: raw, Folder: dir, TaskBranch: "hero/DEMO-1", Repos: []string{"Alice/Portal"}, AgentModel: "claude-opus-5-6"}
			if tt.cwd != "none" {
				c.Cwd = filepath.Join(dir, tt.cwd)
			}
			require.NoError(t, os.MkdirAll(filepath.Join(filepath.Dir(dir), "other"), 0o700))
			c.Input = bytes.ReplaceAll(c.Input, []byte("DIR"), []byte(dir))
			v := j.decide(t.Context(), c)
			require.Equal(t, tt.model, asked)
			if tt.model {
				return
			}
			require.Equal(t, tt.want, v.Decision)
			require.Contains(t, v.Reason, tt.reason)
			require.Empty(t, v.Model)

			c.TaskBranch = "" // a hub that does not name it
			j.decide(t.Context(), c)
			require.True(t, asked)
		})
	}
}
