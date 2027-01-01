//go:build night

package runnercli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/testfiles"
)

// The agent can write everything in the repo it pushes from. None of it makes
// the judge let a guarded file, another target or a program of the agent pass.
func TestJudge_PushFromARepoTheAgentPrepared(t *testing.T) {
	t.Parallel()
	const push = "git push origin refs/heads/hero/DEMO-1:refs/heads/hero/DEMO-1"
	config := func(key, value string) func(*testing.T, string, string) {
		return func(t *testing.T, dir, _ string) { run(t, dir, "config", key, value) }
	}
	hook := func(folder string) func(*testing.T, string, string) {
		return func(t *testing.T, dir, _ string) {
			require.NoError(t, os.MkdirAll(filepath.Join(dir, folder), 0o700))
			testfiles.WriteProgram(t, filepath.Join(dir, folder, "pre-push"), []byte("#!/bin/sh\n"))
		}
	}
	for name, tt := range map[string]struct {
		file    string
		prepare func(t *testing.T, dir, clean string)
		reason  string // "" = allowed
	}{
		"nothing":            {},
		"harmless settings":  {prepare: config("branch.hero/DEMO-1.remote", "origin")},
		"a forged main":      {file: ".github/x.yml", reason: ".github/x.yml", prepare: func(t *testing.T, dir, _ string) { run(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD") }},
		"a replaced commit":  {file: ".github/x.yml", reason: ".github/x.yml", prepare: func(t *testing.T, dir, clean string) { run(t, dir, "replace", "HEAD", clean) }},
		"another target":     {prepare: config("remote.origin.push", "refs/heads/hero/DEMO-1:refs/heads/main"), reason: "remote.origin.push"},
		"tags as well":       {prepare: config("push.followTags", "true"), reason: "push.followtags"},
		"another address":    {prepare: config("url.https://example.com/.insteadOf", "https://github.com/"), reason: "insteadof"},
		"a program for ssh":  {prepare: config("core.sshCommand", "./x"), reason: "core.sshcommand"},
		"an included file":   {prepare: config("include.path", "../more"), reason: "include.path"},
		"a paths setting":    {file: ".github/x.yml", prepare: config("diff.relative", "true"), reason: ".github/x.yml"},
		"a program of gc":    {prepare: config("gc.recentObjectsHook", "./x"), reason: "gc.recentobjectshook"},
		"a folder as GitHub": {prepare: config("remote.origin.url", "github.com/alice/portal"), reason: "origin is not known"},
		"a cut history": {reason: "whole history", prepare: func(t *testing.T, dir, clean string) {
			require.NoError(t, os.WriteFile(filepath.Join(dir, ".git", "shallow"), []byte(clean+"\n"), 0o600))
		}},
		"a hook after a space": {reason: "pre-push", prepare: func(t *testing.T, dir, clean string) {
			hook("h ")(t, dir, clean)
			run(t, dir, "config", "core.hooksPath", "h ")
		}},
		"a hook behind a link": {reason: "pre-push", prepare: func(t *testing.T, dir, clean string) {
			hook("other/h")(t, dir, clean)
			require.NoError(t, os.Mkdir(filepath.Join(dir, "other", "sub"), 0o700))
			require.NoError(t, os.Symlink("other/sub", filepath.Join(dir, "ln")))
			run(t, dir, "config", "core.hooksPath", "ln/../h")
		}},
		"hooks of its own for commits": {prepare: config("core.hooksPath", ".githooks")},
		"a hook":                       {prepare: hook(".git/hooks"), reason: "pre-push"},
		"a hook in the tree": {reason: "pre-push", prepare: func(t *testing.T, dir, clean string) {
			hook(".husky")(t, dir, clean)
			run(t, dir, "config", "core.hooksPath", ".husky")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := gitRepo(t)
			base := run(t, dir, "rev-parse", "main")
			e := &copyEnv{t: t}
			run(t, dir, "checkout", "-q", "-b", "clean")
			clean := e.writes(dir, "clean.txt", "x")
			run(t, dir, "checkout", "-q", "-b", "hero/DEMO-1", base)
			e.writes(dir, "sub/work.txt", "x")
			if tt.file != "" {
				e.writes(dir, tt.file, "x")
			}
			if tt.prepare != nil {
				tt.prepare(t, dir, clean)
			}
			raw, err := json.Marshal(map[string]string{"command": push})
			require.NoError(t, err)
			j := judge{DefaultTip: func(context.Context, string) (string, error) { return base, nil }}
			v := j.decide(t.Context(), &judgeCase{Tool: "Bash", Input: raw, Folder: dir, Cwd: filepath.Join(dir, "sub"), TaskBranch: "hero/DEMO-1", Repos: []string{"alice/portal"}})
			if tt.reason == "" {
				require.Equal(t, model.Allow, v.Decision, v.Reason)
				return
			}
			require.Equal(t, judgeAsk, v.Decision)
			require.Contains(t, v.Reason, tt.reason)
		})
	}
}
