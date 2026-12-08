package runnercli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// fakeGitHub is a bare "github.com" under a temp dir with tggo/iamhero.dev
// on branch main; githubURL points at it for the test.
func fakeGitHub(t *testing.T) (work string) {
	t.Helper()
	root := t.TempDir()
	remote := filepath.Join(root, "tggo", "iamhero.dev.git")
	require.NoError(t, os.MkdirAll(remote, 0o700))
	run(t, remote, "init", "-q", "--bare", "-b", "main")
	work = gitRepo(t)
	run(t, work, "remote", "set-url", "origin", remote)
	run(t, work, "push", "-q", "origin", "main")
	old := githubURL
	githubURL = "file://" + root + "/"
	t.Cleanup(func() { githubURL = old })
	return work
}

func TestMirror_NoCheckoutRunsComeFromOneMirror(t *testing.T) {
	work := fakeGitHub(t)
	cfg := &Config{DataDir: t.TempDir(), MaxRuns: 2} // nothing bound: a machine without a checkout
	ws := &Workspace{Cfg: cfg, Reg: NewRegistry(cfg.DataDir), Now: time.Now}
	ctx := context.Background()

	a, err := ws.Prepare(ctx, "r1", "HERO-1", []string{"tggo/iamhero.dev"})
	require.NoError(t, err)
	mirror := ws.mirrorDir("tggo/iamhero.dev")
	require.DirExists(t, mirror)
	require.Equal(t, "hero/HERO-1", run(t, a.Main(), "branch", "--show-current"))
	require.NoError(t, ws.Release(a))

	// New work on GitHub: the second run's mirror fetch sees it, and the
	// first run's branch in the mirror survives the prune.
	run(t, work, "commit", "-q", "--allow-empty", "-m", "second")
	run(t, work, "push", "-q", "origin", "main")
	b, err := ws.Prepare(ctx, "r2", "HERO-2", []string{"tggo/iamhero.dev"})
	require.NoError(t, err)
	require.Equal(t, run(t, work, "rev-parse", "HEAD"), run(t, b.Main(), "rev-parse", "HEAD"), "the run starts from the fresh default branch")
	require.Contains(t, run(t, mirror, "branch", "--list", "hero/*"), "hero/HERO-1")
	require.Equal(t, "origin/main", run(t, mirror, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"))

	// The folder rules work on a mirror like on a checkout.
	require.NoError(t, ws.Release(b))
	var out bytes.Buffer
	require.NoError(t, ws.Remove(ctx, &out, a.Main(), false))
}

func TestMirror_BoundCheckoutIsStillUsed(t *testing.T) {
	_ = fakeGitHub(t)
	checkout := gitRepo(t)
	ws := newWorkspace(t, checkout)
	f, err := ws.Prepare(context.Background(), "r1", "HERO-1", []string{"tggo/iamhero.dev"})
	require.NoError(t, err)
	fo, err := ws.Reg.Find(f.Main())
	require.NoError(t, err)
	require.Equal(t, checkout, fo.Checkout)
	require.NoDirExists(t, ws.mirrorDir("tggo/iamhero.dev"))
}
