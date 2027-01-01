//go:build night

package runnercli

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMirror_NoCheckoutRunsComeFromOneMirror(t *testing.T) {
	t.Parallel()
	work, url := fakeGitHub(t)
	cfg := &Config{DataDir: t.TempDir(), MaxRuns: 2, github: url} // nothing bound: a machine without a checkout
	ws := &Workspace{Cfg: cfg, Reg: NewRegistry(cfg.DataDir), Now: time.Now}
	ctx := context.Background()

	a, err := ws.Prepare(ctx, "r1", "HERO-1", []string{"alice/portal"})
	require.NoError(t, err)
	mirror := ws.mirrorDir("alice/portal")
	require.DirExists(t, mirror)
	require.Equal(t, "hero/HERO-1", run(t, a.Main(), "branch", "--show-current"))
	require.NoError(t, ws.Release(a))

	// New work on GitHub: the second run's mirror fetch sees it, and the
	// first run's branch in the mirror survives the prune.
	run(t, work, "commit", "-q", "--allow-empty", "-m", "second")
	run(t, work, "push", "-q", "origin", "main")
	b, err := ws.Prepare(ctx, "r2", "HERO-2", []string{"alice/portal"})
	require.NoError(t, err)
	require.Equal(t, run(t, work, "rev-parse", "HEAD"), run(t, b.Main(), "rev-parse", "HEAD"), "the run starts from the fresh default branch")
	require.Contains(t, run(t, mirror, "branch", "--list", "hero/*"), "hero/HERO-1")
	require.Equal(t, "origin/main", run(t, mirror, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"))

	// The folder rules work on a mirror like on a checkout.
	require.NoError(t, ws.Release(b))
	var out bytes.Buffer
	require.NoError(t, ws.Remove(ctx, &out, a.Main(), false))
}
