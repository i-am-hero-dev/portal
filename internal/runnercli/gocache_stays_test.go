package runnercli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The end of the docker client says nothing about the box: the removal is asked until it works.
func TestEndBox_AsksAgainAfterAFailedRemoval(t *testing.T) {
	t.Parallel()
	for name, stopped := range map[string]bool{"a disconnect": false, "a stop": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			gone := errors.New("the client is gone")
			run := func(context.Context) ([]byte, error) {
				if stopped {
					cancel()
				}
				return nil, gone
			}
			var asked atomic.Int32
			remove := func() error {
				if asked.Add(1) < 3 {
					return errors.New("docker is away")
				}
				return nil
			}
			_, err := endBox(ctx, run, remove, time.Millisecond, time.Minute)
			require.ErrorIs(t, err, gone)
			require.NotErrorIs(t, err, errBoxStays)
			require.GreaterOrEqual(t, asked.Load(), int32(3))
		})
	}
}

func TestEndBox_ABoxThatCannotBeRemovedStays(t *testing.T) {
	t.Parallel()
	run := func(context.Context) ([]byte, error) { return nil, errors.New("the client is gone") }
	away := errors.New("docker is away")
	_, err := endBox(context.Background(), run, func() error { return away }, time.Millisecond, 10*time.Millisecond)
	require.ErrorIs(t, err, errBoxStays)
	require.ErrorIs(t, err, away)
}

// A run waits until the removal has answered that it worked or that there is no such box,
// and then starts without a warning. Not parallel: PATH.
func TestWarmGivesWay_WaitsForTheRemoval(t *testing.T) {
	for name, answer := range map[string]string{
		"removed at last":   "exit 0",
		"no such container": "echo 'Error response from daemon: No such container: x'; exit 1",
	} {
		t.Run(name, func(t *testing.T) {
			bin := t.TempDir()
			file := func(name string) string { return filepath.Join(bin, name) }
			asked, back, confirming := file("asked"), file("back"), file("confirming")
			open, answered := file("open"), file("answered")
			// Once Docker is back, its answer is held until the test has looked at the waiter.
			script := "#!/bin/sh\necho x >> " + asked + "\n[ -f " + back + " ] || { echo daemon is away; exit 1; }\n" +
				": > " + confirming + "\nwhile [ ! -f " + open + " ]; do sleep 0.01; done\n: > " + answered + "\n" + answer + "\n"
			require.NoError(t, os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o700)) //nolint:gosec // a fake binary
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			r := newWarmRig(t, false)
			r.l.stopWarm("test").wait()
			r.l.WarmGoCache = func(ctx context.Context) []MirrorResult {
				client := func(context.Context) ([]byte, error) { <-ctx.Done(); return nil, errors.New("the client is gone") }
				_, err := endBox(ctx, client, func() error { return removeWarmBox(ctx, bin) }, time.Millisecond, time.Minute)
				return []MirrorResult{{BoxStays: errors.Is(err, errBoxStays)}}
			}
			r.l.warmNotBefore = time.Time{}
			r.l.Work.warmDue.Store(true)
			require.True(t, r.l.warmIfDue(context.Background()))
			done := make(chan struct{})
			stopped := r.l.stopWarm("run " + warmRunA)
			go func() { defer close(done); stopped.wait() }()

			require.Eventually(t, func() bool {
				b, err := os.ReadFile(asked)
				return err == nil && len(b) >= 3*len("x\n")
			}, 20*time.Second, time.Millisecond, "asked again after a failure")
			select {
			case <-done:
				t.Fatal("the run went on while the box may still run")
			default:
			}
			require.NoError(t, os.WriteFile(back, nil, 0o600))
			require.Eventually(t, func() bool { _, err := os.Stat(confirming); return err == nil }, 20*time.Second, time.Millisecond)
			select {
			case <-done:
				t.Fatal("the run went on before Docker answered")
			case <-time.After(100 * time.Millisecond):
			}
			require.NoError(t, os.WriteFile(open, nil, 0o600))
			select {
			case <-done:
			case <-time.After(20 * time.Second):
				t.Fatal("the run still waits")
			}
			require.FileExists(t, answered)
			require.Zero(t, r.logged("the container of the go cache warm-up still runs"))
		})
	}
}

// Nobody stopped the warm-up, and still its folder may be written into: nothing else is built.
func TestWarm_ABoxThatStaysEndsTheWarmUp(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	require.NoError(t, os.MkdirAll(sharedGoCache(data), 0o700))
	first, _ := goMirror(t)
	second, _ := goMirror(t)
	builds := 0
	cw := &cacheWarmer{dataDir: data, build: func(_ context.Context, _, cache, _ string) error {
		builds++
		require.NoError(t, os.WriteFile(filepath.Join(cache, "entry"), []byte("new"), 0o600))
		return errBoxStays
	}}
	got := cw.warm(context.Background(), []string{first, second})
	require.Len(t, got, 1)
	require.True(t, got[0].BoxStays)
	require.False(t, got[0].Done)
	require.Equal(t, 1, builds)
	require.NoFileExists(t, filepath.Join(sharedGoCache(data), "entry"), "nothing was swapped in")
	again := cw.warm(context.Background(), []string{first})
	require.Len(t, again, 1, "the commit was not recorded")
}

// While the box of an earlier warm-up cannot be removed, no next one begins. Not parallel: PATH.
func TestWarmGoCache_NotBegunWhileTheRemovalFails(t *testing.T) {
	data, bin := t.TempDir(), t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(data, "mirrors", "github.com", "acme", "shop.git"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\necho daemon is away\nexit 1\n"), 0o700)) //nolint:gosec // a fake binary
	t.Setenv("PATH", bin)
	got := (&Workspace{Cfg: &Config{DataDir: data}}).WarmGoCache(context.Background())
	require.Len(t, got, 1)
	require.True(t, got[0].BoxStays)
	require.Contains(t, got[0].Reason, "not begun")
	require.NoDirExists(t, filepath.Join(data, "gocache", "warm"))
}
