//go:build night

package runnercli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/pkg/utc"
)

// Only a worktree that holds nothing of its own goes.
func TestOldWorktrees_Sweep(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	temp, elsewhere := realPath(t.TempDir()), realPath(t.TempDir())
	checkout := filepath.Join(elsewhere, "checkout")
	git := func(dir string, args ...string) {
		t.Helper()
		_, err := Git(ctx, dir, append([]string{"-c", "user.name=alice", "-c", "user.email=alice@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		require.NoError(t, err)
	}
	git(elsewhere, "init", "-q", "-b", "main", checkout)
	require.NoError(t, os.WriteFile(filepath.Join(checkout, "a.txt"), []byte("a"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(checkout, ".gitignore"), []byte("bin\n"), 0o600))
	git(checkout, "add", ".")
	git(checkout, "commit", "-q", "-m", "first")
	add := func(path string) string {
		git(checkout, "worktree", "add", "-q", "--detach", path)
		return path
	}
	write := func(dir, name string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("mine"), 0o600))
	}
	over, ignored := add(filepath.Join(temp, "over")), add(filepath.Join(temp, "deep", "ignored"))
	write(ignored, "bin")
	kept := map[string]string{
		"has a changed file":           add(filepath.Join(temp, "changed")),
		"has a new file":               add(filepath.Join(temp, "new")),
		"has a commit on no branch":    add(filepath.Join(temp, "commit")),
		"is locked":                    add(filepath.Join(temp, "locked")),
		"a program works in it":        add(filepath.Join(temp, "used")),
		"is not under the temp folder": add(filepath.Join(elsewhere, "mine")),
		"is on a branch":               filepath.Join(temp, "branch"),
		"is the checkout":              checkout,
	}
	write(kept["has a changed file"], "a.txt")
	write(kept["has a new file"], "b.txt")
	write(kept["has a commit on no branch"], "a.txt")
	git(kept["has a commit on no branch"], "commit", "-q", "-am", "loose")
	git(checkout, "worktree", "lock", kept["is locked"])
	git(checkout, "worktree", "add", "-q", "-b", "topic", kept["is on a branch"])

	o := &oldWorktrees{
		checkouts: []string{checkout}, temps: []string{temp}, log: zap.NewNop(),
		inUse: func(context.Context) (string, error) { return "p1\nn" + kept["a program works in it"] + "/x\n", nil },
	}
	gone, err := o.sweep(ctx, utc.Now().Add(oldWorktreeAge-time.Hour))
	require.NoError(t, err)
	assert.Empty(t, gone, "touched less than a day ago")

	day := utc.Now().Add(oldWorktreeAge + time.Hour)
	o.inUse, o.checkouts = func(context.Context) (string, error) { return "", errors.New("no list") }, []string{checkout}
	gone, err = o.sweep(ctx, day)
	require.Error(t, err)
	assert.Empty(t, gone, "not known what is in use")

	o.inUse = func(context.Context) (string, error) { return "p1\nn" + kept["a program works in it"] + "/x\n", nil }
	gone, err = o.sweep(ctx, day)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{over, ignored}, gone)
	assert.NoDirExists(t, over)
	assert.NoDirExists(t, ignored)
	for why, path := range kept {
		assert.DirExists(t, path, why)
	}
}
