package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// HERO-345: a symlink on the default branch is refused, not extracted.
func TestExportDefault_RefusesSymlinks(t *testing.T) {
	t.Parallel()
	repo := gitRepo(t)
	require.NoError(t, os.Symlink("/etc/passwd", filepath.Join(repo, "link")))
	run(t, repo, "add", "link")
	run(t, repo, "commit", "-q", "-m", "link")
	run(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	dir := filepath.Join(t.TempDir(), "out")
	require.Error(t, exportDefault(context.Background(), repo, dir))
	_, err := os.Lstat(filepath.Join(dir, "link"))
	require.Error(t, err)
}

func TestExportDefault_PlainTree(t *testing.T) {
	t.Parallel()
	repo := gitRepo(t)
	require.NoError(t, os.WriteFile(filepath.Join(repo, "SKILL.md"), []byte("hi"), 0o600))
	run(t, repo, "add", "SKILL.md")
	run(t, repo, "commit", "-q", "-m", "skill")
	run(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	dir := filepath.Join(t.TempDir(), "out")
	require.NoError(t, exportDefault(context.Background(), repo, dir))
	b, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	require.NoError(t, err)
	require.Equal(t, "hi", string(b))
}

// HERO-345: no clone of the run means no mocks, never the agent's folder.
func TestPrepareMocks_RefusesWithoutCheckout(t *testing.T) {
	v := &verifier{CacheDir: t.TempDir()}
	p := &VerifyPlan{Folder: t.TempDir(), Browser: &BrowserSpec{Mocks: "mocks"}}
	_, err := v.prepareMocks(context.Background(), p, "n")
	require.ErrorContains(t, err, "clone of the run")
}

// HERO-346: mockapot's admin changes need a token the app does not get.
func TestMocks_AdminTokenIsSetAndNotInAppEnv(t *testing.T) {
	m := &checkMocks{Dir: "/d", Container: "c-mocks", AdminToken: "tok123"}
	require.Contains(t, strings.Join(m.runArgs("net"), " "), "MOCKAPOT_ADMIN_TOKEN=tok123")
	perService, service := m.composeMocks([]string{"web"})
	require.Contains(t, service, "MOCKAPOT_ADMIN_TOKEN")
	require.Contains(t, service, "tok123")
	require.NotContains(t, perService, "tok123")
}

// A mocks folder that is not on the default branch fails the check and
// leaves no browser-mocks/<name> folder behind.
func TestPrepareMocks_FailureLeavesNoFolder(t *testing.T) {
	t.Parallel()
	repo := gitRepo(t)
	run(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	cache := t.TempDir()
	v := &verifier{CacheDir: cache}
	p := &VerifyPlan{Folder: t.TempDir(), Checkout: repo, Browser: &BrowserSpec{Mocks: "mocks"}}
	_, err := v.prepareMocks(context.Background(), p, "n")
	require.ErrorContains(t, err, "not a folder on the default branch")
	require.NoDirExists(t, filepath.Join(cache, "browser-mocks", "n"))
}
