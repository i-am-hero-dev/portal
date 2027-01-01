package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// HERO-330: a reused clone whose .git became a gitdir: file is refused
// before host git touches it, even when the checkout has no branch yet.
func TestCatchUpClone_RefusesGitdirFileBeforeAnyGit(t *testing.T) {
	t.Parallel()
	_, checkout, dir := cloneFor(t)
	require.NoError(t, os.RemoveAll(filepath.Join(dir, ".git")))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: /etc\n"), 0o600))
	err := catchUpClone(context.Background(), dir, checkout, "hero/NOPE-1", nil)
	require.ErrorIs(t, err, ErrUnsafeClone)
}

// HERO-330: a symlinked info/exclude must not send the append elsewhere.
func TestExcludeOutDir_SymlinkedExcludeDoesNotEscape(t *testing.T) {
	t.Parallel()
	_, _, dir := cloneFor(t)
	victim := filepath.Join(t.TempDir(), "victim")
	require.NoError(t, os.WriteFile(victim, []byte("keep\n"), 0o600))
	ex := filepath.Join(dir, ".git", "info", "exclude")
	require.NoError(t, os.MkdirAll(filepath.Dir(ex), 0o750))
	require.NoError(t, os.RemoveAll(ex))
	require.NoError(t, os.Symlink(victim, ex))
	require.Error(t, excludeOutDir(context.Background(), dir))
	b, err := os.ReadFile(victim)
	require.NoError(t, err)
	require.Equal(t, "keep\n", string(b))
}
