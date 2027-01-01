package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// fakeGitHub is a bare "github.com" under a temp dir with alice/portal
// on branch main; url is for Config.github.
func fakeGitHub(t *testing.T) (work, url string) {
	t.Helper()
	root := t.TempDir()
	remote := filepath.Join(root, "alice", "portal.git")
	require.NoError(t, os.MkdirAll(remote, 0o700))
	run(t, remote, "init", "-q", "--bare", "-b", "main")
	work = gitRepo(t)
	run(t, work, "remote", "set-url", "origin", remote)
	run(t, work, "push", "-q", "origin", "main")
	return work, "file://" + root + "/"
}

func TestMirror_BoundCheckoutIsStillUsed(t *testing.T) {
	t.Parallel()
	_, url := fakeGitHub(t)
	checkout := gitRepo(t)
	ws := newWorkspace(t, checkout)
	ws.Cfg.github = url
	f, err := ws.Prepare(context.Background(), "r1", "HERO-1", []string{"alice/portal"})
	require.NoError(t, err)
	fo, err := ws.Reg.Find(f.Main())
	require.NoError(t, err)
	require.Equal(t, checkout, fo.Checkout)
	require.NoDirExists(t, ws.mirrorDir("alice/portal"))
}
