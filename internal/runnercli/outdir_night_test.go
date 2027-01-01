//go:build night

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
		ID: runA, TaskKey: "HERO-1", Mode: model.ModeAuto, Repos: []string{"alice/portal"},
		MCPToken: "ihr_run", EndpointBase: "https://c.example", EndpointKey: "ck-12345678",
	}}
	l := newLoop(t, hub.mock(t))
	l.Cfg.Repos = map[string]string{"alice/portal": checkout}
	l.Cfg.NoGH = true
	l.StartAgent = func(_ context.Context, a *AgentRun) (<-chan error, func(), error) {
		act(filepath.Join(a.Workspace, "portal"))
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
	t.Parallel()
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
	t.Parallel()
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
