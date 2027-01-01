package runnercli

import (
	"context"
	"html"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
)

// drainMock is h, but the report of a running run does not return before finish.
func drainMock(t *testing.T, h *scriptHub, finish chan struct{}) *mocks.Transport {
	t.Helper()
	s := h.script(t)
	s.report = func(ctx context.Context, id string, rep *proto.Report) (*proto.ReportReply, error) {
		reply, err := h.report(ctx, id, rep)
		if rep.State == model.RunRunning {
			select {
			case <-finish:
			case <-ctx.Done():
			}
		}
		return reply, err
	}
	return hubMock(t, s)
}

func TestDrain_FinishesTheRunThenRestartsWithoutTakingMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := &scriptHub{runs: []*proto.Run{
			{ID: runA, Mode: model.ModeTest, TaskKey: "DEMO-1"},
			{ID: "0123456789abcdef0123456a", Mode: model.ModeTest, TaskKey: "DEMO-2"},
		}, folders: map[string]bool{}}
		finish := make(chan struct{})
		l := newLoop(t, drainMock(t, hub, finish), "true")
		t.Setenv("IAMHERO_RUNNER_CONFIG", filepath.Join(t.TempDir(), "runner.json"))
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- l.Leases(ctx) }()
		for last(hub.states()) != model.RunRunning {
			select {
			case <-hub.news():
			case <-ctx.Done():
				t.Fatalf("no running report: %v", hub.states())
			}
		}
		require.NoError(t, RequestRestart(l.Cfg.DataDir))
		time.Sleep(4 * time.Second) // virtual time, past the full runner's 3 s wait
		require.True(t, restartRequested(l.Cfg.DataDir), "the active run delays the restart")
		close(finish)

		err := <-done
		require.ErrorIs(t, err, ErrRestart)
		require.Equal(t, model.RunCleaned, last(hub.states()), "the run in progress finished first")
		hub.mu.Lock()
		require.Len(t, hub.runs, 1, "no new work was taken while draining")
		hub.mu.Unlock()
		require.False(t, restartRequested(l.Cfg.DataDir), "the request is consumed")
	})
}

func TestCopySelf_RenamesIntoPlace(t *testing.T) {
	t.Parallel()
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

// The tests never look at the config folder of the machine's own runner: a
// loop here would take its restart request.
func TestRestartFile_NotOfTheMachinesRunner(t *testing.T) {
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	require.NotEqual(t, filepath.Join(home, ".config", "iamhero"), filepath.Dir(restartFile(t.TempDir())))
}
