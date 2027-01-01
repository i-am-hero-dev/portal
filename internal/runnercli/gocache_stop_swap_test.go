package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

// A stop that comes after the old cache was moved aside: the run waits for the new one.
func TestWarmGivesWay_ASwapEndsBeforeTheRun(t *testing.T) {
	t.Parallel()
	r := newWarmRig(t, false)
	r.l.stopWarm("test").wait()
	data := r.l.Cfg.DataDir
	entry := filepath.Join(sharedGoCache(data), "entry")
	require.NoError(t, os.MkdirAll(sharedGoCache(data), 0o700))
	require.NoError(t, os.WriteFile(entry, []byte("old"), 0o600))
	mirror, _ := goMirror(t)
	moved, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release() // also when the test fails before it gets there
	cw := &cacheWarmer{dataDir: data, movedAside: func() { close(moved); <-resume },
		build: func(_ context.Context, _, cache, _ string) error {
			return os.WriteFile(filepath.Join(cache, "entry"), []byte("new"), 0o600)
		}}
	r.l.WarmGoCache = func(ctx context.Context) []MirrorResult { return cw.warm(ctx, []string{mirror}) }
	found := make(chan string, 1) // what the run finds in the cache when it prepares
	r.l.Repair.Prepare = func(context.Context, *proto.Run) error {
		b, err := os.ReadFile(entry) //nolint:gosec // test file
		found <- string(b)
		return err
	}
	r.l.warmNotBefore = time.Time{}
	r.l.Work.warmDue.Store(true)
	require.True(t, r.l.warmIfDue(context.Background()))
	select {
	case <-moved:
	case <-time.After(10 * time.Second):
		t.Fatal("the swap did not begin")
	}

	r.run(warmRunA)
	select {
	case got := <-found:
		t.Fatalf("the run prepared during the swap and found %q", got)
	case <-time.After(100 * time.Millisecond):
	}
	release()
	require.Equal(t, "new", <-found)
}
