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

func TestAuto_EmptyScratchRunStaysOutOfReview(t *testing.T) {
	hub := &autoHub{run: &proto.Run{ID: runA, TaskKey: "HERO-1", Mode: model.ModeAuto, MCPToken: "ihr_run", EndpointBase: "https://c.example", EndpointKey: "ck-12345678"}}
	l := newLoop(t, hub.mock(t))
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
	t.Parallel()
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
