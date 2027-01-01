//go:build night

package runnercli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Making a merge again and reading a signature run programs that a repo names.
func TestGuardedChanges_RunsNothingOfTheRepo(t *testing.T) {
	t.Parallel()
	dir := gitRepo(t)
	e := &copyEnv{t: t}
	base := e.writes(dir, "a.txt", "1\n")
	run(t, dir, "checkout", "-q", "-b", "side")
	side := e.writes(dir, "a.txt", "2\n")
	run(t, dir, "checkout", "-q", "-b", "hero/DEMO-1", base)
	e.writes(dir, "a.txt", "3\n")
	run(t, dir, "-c", "user.email=o@example.com", "-c", "user.name=o", "merge", "-q", "-s", "ours", "-m", "m", side)
	mark := filepath.Join(t.TempDir(), "ran")
	run(t, dir, "config", "merge.x.driver", "touch "+mark)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".git", "info"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".git", "info", "attributes"), []byte("a.txt merge=x\n"), 0o600))
	hits, err := guardedChanges(t.Context(), dir, base, "hero/DEMO-1")
	require.NoError(t, err)
	require.Zero(t, hits)
	_, err = ownCommits(t.Context(), dir, "hero/DEMO-1", base)
	require.NoError(t, err)
	require.NoFileExists(t, mark)
}

func TestGithubDefault_AsksOrigin(t *testing.T) {
	t.Parallel()
	checkout, other := pushedBranch(t)
	run(t, checkout, "update-ref", "refs/remotes/origin/main", "hero/HERO-1")
	moved := (&copyEnv{t: t, other: other}).mainMoves("main.txt", "main")
	sha, err := githubDefault(t.Context(), checkout)
	require.NoError(t, err)
	require.Equal(t, moved, sha)
	require.Equal(t, "commit", run(t, checkout, "cat-file", "-t", sha), "it is fetched")

	run(t, checkout, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
	_, err = githubDefault(t.Context(), checkout)
	require.Error(t, err)
	j := judge{DefaultTip: func(context.Context, string) (string, error) { return "", errors.New("offline") }}
	run(t, checkout, "remote", "set-url", "origin", "https://github.com/alice/portal")
	_, err = j.checkPush(t.Context(), &judgeCase{Repos: []string{"alice/portal"}}, checkout, checkout)
	require.ErrorContains(t, err, "cannot be read from GitHub")
}

// A checkout without the whole history was delivered before, and still is.
func TestGuardedChanges_ShallowCheckout(t *testing.T) {
	t.Parallel()
	_, other := pushedBranch(t)
	origin := run(t, other, "remote", "get-url", "origin")
	dir := filepath.Join(t.TempDir(), "shallow")
	(&copyEnv{t: t, other: other}).mainMoves("second.txt", "x")
	run(t, t.TempDir(), "clone", "-q", "--depth=1", "file://"+origin, dir)
	run(t, dir, "checkout", "-q", "-b", "hero/DEMO-1")
	(&copyEnv{t: t}).writes(dir, ".github/x.yml", "x")
	hits, err := guardedChanges(t.Context(), dir, "origin/main", "hero/DEMO-1")
	require.NoError(t, err)
	require.Equal(t, []string{".github/x.yml"}, hits.blocked)
}
