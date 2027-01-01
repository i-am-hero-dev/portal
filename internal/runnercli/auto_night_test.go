//go:build night

package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func TestAuto_CloneAgentCommitFetchDeliverHandover(t *testing.T) {
	t.Parallel()
	checkout := gitRepo(t)
	run(t, checkout, "update-ref", "refs/remotes/origin/main", "HEAD")
	hub := &autoHub{run: &proto.Run{
		ID: runA, TaskKey: "HERO-1", Mode: model.ModeAuto, Repos: []string{"alice/portal"},
		MCPToken: "ihr_run", EndpointBase: "https://gateway.example.com", EndpointKey: "ck-12345678",
	}}
	l := newLoop(t, hub.mock(t))
	l.Cfg.Repos = map[string]string{"alice/portal": checkout}
	l.Cfg.NoGH = true
	var got *AgentRun
	l.StartAgent = func(_ context.Context, a *AgentRun) (<-chan error, func(), error) {
		got = a
		// The "agent": commits in its clone, as claude would.
		dir := filepath.Join(a.Workspace, "portal")
		require.NoError(t, os.WriteFile(filepath.Join(dir, "done.txt"), []byte("x"), 0o600))
		run(t, dir, "add", "done.txt")
		run(t, dir, "-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "-m", "agent work")
		done := make(chan error, 1)
		done <- nil
		return done, func() {}, nil
	}
	runUntil(t, l, func() bool { return hub.last().State == model.RunCleaned })

	require.NotNil(t, got)
	require.Equal(t, filepath.Join(l.Cfg.DataDir, "runs", "HERO-1"), got.Workspace)
	require.Equal(t, []string{filepath.Join(checkout, ".git", "objects")}, got.Objects, "the clone's object store, read-only")
	require.Equal(t, "https://gateway.example.com", got.Endpoint.Base, "the project's endpoint from the lease")
	require.Len(t, got.SessionID, 36, "a session id known before start")
	st, err := os.Stat(filepath.Join(got.Workspace, "portal", ".git"))
	require.NoError(t, err)
	require.True(t, st.IsDir(), "an auto run gets a clone, not a worktree")

	require.NotEmpty(t, run(t, checkout, "log", "--oneline", "main..hero/HERO-1"), "the agent's commit was fetched into the checkout")
	require.Equal(t, "main", run(t, checkout, "branch", "--show-current"))
	require.Len(t, hub.delivered, 1)
	require.Contains(t, hub.delivered[0].NeedsPR, "needs PR", "no gh, no app here: the flag")
	require.Equal(t, 0, hub.handover, "no PR (needs PR flag): not handed over to review")
	var sawSession bool
	for _, r := range hub.reports {
		sawSession = sawSession || r.SessionID == got.SessionID
	}
	require.True(t, sawSession, "the session id reached the hub")
	_, err = os.Stat(got.ConfigDir)
	require.True(t, os.IsNotExist(err), "the run's claude config is deleted")

	facts, _ := l.workspace().facts(context.Background(), filepath.Join(got.Workspace, "portal"))
	require.True(t, facts.IsOurs)
	require.False(t, facts.Dirty, "fetched out: nothing in the clone the checkout lacks")
}
