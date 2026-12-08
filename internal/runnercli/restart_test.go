package runnercli

import (
	"context"
	"html"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func TestDrain_FinishesTheRunThenRestartsWithoutTakingMore(t *testing.T) {
	hub := &scriptHub{runs: []*proto.Run{
		{ID: runA, Mode: model.ModeTest},
		{ID: "0123456789abcdef0123456a", Mode: model.ModeTest},
	}, folders: map[string]bool{}}
	l := newLoop(t, hub, "sleep", "0.3")
	t.Setenv("IAMHERO_RUNNER_CONFIG", filepath.Join(t.TempDir(), "runner.json"))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- l.Leases(ctx) }()
	require.Eventually(t, func() bool {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return len(hub.runs) == 1 // the first run is going
	}, 5*time.Second, 5*time.Millisecond)
	require.NoError(t, RequestRestart(l.Cfg.DataDir))

	err := <-done
	require.ErrorIs(t, err, ErrRestart)
	require.Equal(t, model.RunCleaned, last(hub.states()), "the run in progress finished first")
	hub.mu.Lock()
	require.Len(t, hub.runs, 1, "no new work was taken while draining")
	hub.mu.Unlock()
	require.False(t, restartRequested(l.Cfg.DataDir), "the request is consumed")
}

func TestCopySelf_RenamesIntoPlace(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "bin", "iamhero")
	require.NoError(t, os.MkdirAll(filepath.Dir(dst), 0o755))
	require.NoError(t, os.WriteFile(dst, []byte("old"), 0o755)) //nolint:gosec // test executable
	before, err := os.Stat(dst)
	require.NoError(t, err)
	require.NoError(t, CopySelf(dst))
	after, err := os.Stat(dst)
	require.NoError(t, err)
	require.Greater(t, after.Size(), int64(1000), "the test binary was copied")
	require.False(t, os.SameFile(before, after), "a new file (inode), not an overwrite in place")
	_, err = os.Stat(dst + ".new")
	require.True(t, os.IsNotExist(err))
}

func TestPlistPathRe_RoundTripsTheInstalledPath(t *testing.T) {
	const path = "/opt/a&b/bin:/usr/bin"
	m := plistPathRe.FindSubmatch([]byte(Plist("/x/iamhero", path)))
	require.NotNil(t, m)
	require.Equal(t, path, html.UnescapeString(string(m[1])), "install reuses exactly the installed PATH")
}
