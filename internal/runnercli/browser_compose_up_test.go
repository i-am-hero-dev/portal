package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// HERO-329: compose never reads the run folder's .env; and a Dockerfile that
// the agent turned into a link is refused before docker sees it.
func TestComposeUp_NoDotEnvAndDockerfileLinkRefused(t *testing.T) {
	checkout := gitRepo(t)
	require.NoError(t, os.WriteFile(filepath.Join(checkout, "compose.yaml"), []byte("services:\n  app:\n    build: .\n"), 0o600))
	run(t, checkout, "add", "compose.yaml")
	run(t, checkout, "commit", "-q", "-m", "compose")
	run(t, checkout, "update-ref", "refs/remotes/origin/main", "HEAD")
	folder := t.TempDir()
	fd := &fakeDocker{}
	v := &verifier{CacheDir: t.TempDir(), docker: fd.run}
	p := &VerifyPlan{Folder: folder, Checkout: checkout, Browser: &BrowserSpec{Compose: "compose.yaml", Service: "app"}}

	up, err := v.composeUp(context.Background(), p, "chk", nil)
	require.NoError(t, err)
	up.cleanup()
	require.NotEmpty(t, fd.calls)
	require.True(t, strings.HasPrefix(fd.calls[0], "compose --env-file /dev/null "), fd.calls[0])

	require.NoError(t, os.Symlink("/etc/hosts", filepath.Join(folder, "Dockerfile")))
	_, err = v.composeUp(context.Background(), p, "chk", nil)
	require.ErrorContains(t, err, "link")
}

// A compose run that fails after the temp folder was made still removes it
// through up.cleanup.
func TestComposeUp_FailedStartRemovesTempFolder(t *testing.T) {
	checkout := gitRepo(t)
	require.NoError(t, os.WriteFile(filepath.Join(checkout, "compose.yaml"), []byte("services:\n  app:\n    image: x\n"), 0o600))
	run(t, checkout, "add", "compose.yaml")
	run(t, checkout, "commit", "-q", "-m", "compose")
	run(t, checkout, "update-ref", "refs/remotes/origin/main", "HEAD")
	cache := t.TempDir()
	v := &verifier{CacheDir: cache, docker: func(context.Context, ...string) (string, int, error) {
		return "", 0, context.Canceled
	}}
	p := &VerifyPlan{Folder: t.TempDir(), Checkout: checkout, Browser: &BrowserSpec{Compose: "compose.yaml", Service: "app"}}
	up, err := v.composeUp(context.Background(), p, "chk", nil)
	require.Error(t, err)
	up.cleanup()
	left, _ := filepath.Glob(filepath.Join(cache, "compose-*"))
	require.Empty(t, left)
}
