package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// cloneFor prepares an auto-run clone of a fresh checkout and returns both.
func cloneFor(t *testing.T) (ws *Workspace, checkout, dir string) {
	t.Helper()
	checkout = gitRepo(t)
	ws = newWorkspace(t, checkout)
	f, err := ws.PrepareClones(context.Background(), "r1", "HERO-1", []string{"tggo/iamhero.dev"})
	require.NoError(t, err)
	return ws, checkout, f.Main()
}

func commitIn(t *testing.T, dir, msg string) string {
	t.Helper()
	run(t, dir, "-c", "user.email=a@e", "-c", "user.name=a", "commit", "-q", "--allow-empty", "-m", msg)
	return run(t, dir, "rev-parse", "HEAD")
}

// An agent points the clone at another private repo on the host (an
// alternate) and its branch at that repo's commit: the fetch out must not
// carry the other repo's history.
func TestFetchOut_AlternateToAnotherRepoIsCut(t *testing.T) {
	ws, checkout, dir := cloneFor(t)
	secret := gitRepo(t)
	leak := commitIn(t, secret, "secret history")
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".git", "objects", "info", "alternates"),
		[]byte(filepath.Join(checkout, ".git", "objects")+"\n"+filepath.Join(secret, ".git", "objects")+"\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".git", "refs", "heads", "hero", "HERO-1"), []byte(leak+"\n"), 0o600))
	// And a config include that would pull in more.
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[include]\n\tpath = "+filepath.Join(secret, ".git", "config")+"\n"), 0o600))

	errs := ws.FetchOut(context.Background(), Folders{Repos: []string{dir}})
	require.NotEmpty(t, errs, "the leaked commit is not reachable once alternates are reset")
	_, err := Git(context.Background(), checkout, "cat-file", "-e", leak)
	require.Error(t, err, "the other repo's commit never reaches the checkout")
	cfg, _ := os.ReadFile(filepath.Join(dir, ".git", "config")) //nolint:errcheck // checked below
	require.NotContains(t, string(cfg), "include")
}

func TestFetchOut_SymlinkInGitRefused(t *testing.T) {
	ws, checkout, dir := cloneFor(t)
	require.NoError(t, os.Symlink(filepath.Join(checkout, ".git", "HEAD"), filepath.Join(dir, ".git", "refs", "heads", "planted")))
	errs := ws.FetchOut(context.Background(), Folders{Repos: []string{dir}})
	require.Len(t, errs, 1)
	require.ErrorIs(t, errs[0], ErrUnsafeClone)
	fo, err := ws.Reg.Find(dir)
	require.NoError(t, err)
	require.False(t, fo.Fetched, "nothing fetched from an unsafe clone")
}

func TestFetchOut_UncommittedWorkKeepsTheCloneDirty(t *testing.T) {
	ws, _, dir := cloneFor(t)
	commitIn(t, dir, "agent work")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not committed"), 0o600))
	require.Empty(t, ws.FetchOut(context.Background(), Folders{Repos: []string{dir}}))
	facts, _ := ws.facts(context.Background(), dir)
	require.True(t, facts.Dirty, "fetched, but an untracked file would be lost")
	require.NoError(t, ws.Release(Folders{Repos: []string{dir}}))
	err := ws.Remove(context.Background(), os.Stdout, dir, false)
	require.Error(t, err)
	require.True(t, strings.Contains(err.Error(), "uncommitted"), err.Error())
}

func TestWorktree_DoesNotReuseAnAgentClone(t *testing.T) {
	ws, _, dir := cloneFor(t)
	require.NoError(t, ws.Release(Folders{Repos: []string{dir}}))
	_, err := ws.Prepare(context.Background(), "r2", "HERO-1", []string{"tggo/iamhero.dev"})
	require.ErrorContains(t, err, "clone of an earlier agent run")
}
