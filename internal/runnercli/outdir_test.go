package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// repoAutoRun sets up an auto run on one repo whose "agent" is act.
func repoAutoRun(t *testing.T, act func(dir string)) *autoHub {
	t.Helper()
	checkout := gitRepo(t)
	run(t, checkout, "update-ref", "refs/remotes/origin/main", "HEAD")
	hub := &autoHub{run: &proto.Run{
		ID: runA, TaskKey: "HERO-1", Mode: model.ModeAuto, Repos: []string{"tggo/iamhero.dev"},
		MCPToken: "ihr_run", EndpointBase: "https://c.example", EndpointKey: "ck-12345678",
	}}
	l := newLoop(t, hub)
	l.Cfg.Repos = map[string]string{"tggo/iamhero.dev": checkout}
	l.Cfg.NoGH = true
	l.StartAgent = func(_ context.Context, a *AgentRun) (<-chan error, func(), error) {
		act(filepath.Join(a.Workspace, "iamhero.dev"))
		done := make(chan error, 1)
		done <- nil
		return done, func() {}, nil
	}
	runUntil(t, l, func() bool { return hub.last().State == model.RunCleaned })
	return hub
}

// A text task (HERO-311): the agent writes hero-out/ and commits nothing;
// the file goes to the task, no branch is delivered, the task goes to review.
func TestAuto_RepoTextResultGoesToTheTask(t *testing.T) {
	var status string
	hub := repoAutoRun(t, func(dir string) {
		out := filepath.Join(dir, outDirName)
		st, err := os.Stat(out) //nolint:gosec // G703: the test's own temp folder
		require.NoError(t, err, "the runner made hero-out/ before the agent started")
		require.True(t, st.IsDir())
		require.NoError(t, os.WriteFile(filepath.Join(out, "text.md"), []byte("hello"), 0o600)) //nolint:gosec // G703: the test's own temp folder
		status = run(t, dir, "status", "--porcelain")
	})
	require.Empty(t, strings.TrimSpace(status), "git ignores hero-out/: a result is never committed by accident")
	hub.mu.Lock()
	defer hub.mu.Unlock()
	require.Equal(t, []string{"text.md:5"}, hub.attached)
	require.Empty(t, hub.delivered, "no commits: no branch, no PR")
	require.Equal(t, 1, hub.handover)
}

// HERO-280: a green run that left nothing stays out of review and its line says why.
func TestAuto_RepoRunWithNoResultStaysOutOfReview(t *testing.T) {
	hub := repoAutoRun(t, func(string) {})
	hub.mu.Lock()
	defer hub.mu.Unlock()
	require.Equal(t, 0, hub.handover)
	require.Empty(t, hub.attached)
	var why string
	for _, r := range hub.reports {
		if r.State == model.RunExited {
			why = r.Error
		}
	}
	require.Contains(t, why, "the agent left no result: no commits and no files in hero-out/")
}

func TestAuto_EmptyScratchRunStaysOutOfReview(t *testing.T) {
	hub := &autoHub{run: &proto.Run{ID: runA, TaskKey: "HERO-1", Mode: model.ModeAuto, MCPToken: "ihr_run", EndpointBase: "https://c.example", EndpointKey: "ck-12345678"}}
	l := newLoop(t, hub)
	l.StartAgent = func(context.Context, *AgentRun) (<-chan error, func(), error) {
		done := make(chan error, 1)
		done <- nil
		return done, func() {}, nil
	}
	runUntil(t, l, func() bool { return hub.last().State == model.RunCleaned })
	hub.mu.Lock()
	defer hub.mu.Unlock()
	require.Equal(t, 0, hub.handover)
}

// A second run of the task starts with an empty hero-out/: the old files
// are not its result. The exclude line is written once.
func TestPrepareOutDir_ClearsAndExcludesOnce(t *testing.T) {
	repo := gitRepo(t)
	f := Folders{Repos: []string{repo}}
	ctx := context.Background()
	require.NoError(t, prepareOutDir(ctx, f))
	require.NoError(t, os.WriteFile(filepath.Join(outDir(f), "old.md"), []byte("x"), 0o600))
	require.NoError(t, prepareOutDir(ctx, f))
	files, err := resultFiles(outDir(f))
	require.NoError(t, err)
	require.Empty(t, files)
	b, err := os.ReadFile(filepath.Join(repo, ".git", "info", "exclude"))
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(b), "/hero-out/"))
}

func TestAgentPrompt_SaysWhereATextResultGoes(t *testing.T) {
	p := agentPrompt(&proto.Run{TaskKey: "HERO-7", Repos: []string{"a/b"}}, "/r/HERO-7")
	require.Contains(t, p, "write it as files in /r/HERO-7/b/hero-out and commit nothing")
	require.Contains(t, p, "attachment_download_url")
	p = agentPrompt(&proto.Run{TaskKey: "HERO-7"}, "/r/x")
	require.Contains(t, p, "files in /r/x and commit nothing")
}
