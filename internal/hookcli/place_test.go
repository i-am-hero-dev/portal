package hookcli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlace_WorktreeAndSymlinkNameTheMainCheckout(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	main, tree, link := filepath.Join(base, "main"), filepath.Join(base, "elsewhere", "tree"), filepath.Join(base, "link")
	git := func(args ...string) {
		out, gerr := exec.Command("git", args...).CombinedOutput() //nolint:gosec // fixed arguments of a test
		require.NoError(t, gerr, string(out))
	}
	git("init", "-q", main)
	git("-C", main, "-c", "user.name=alice", "-c", "user.email=alice@example.com", "commit", "-q", "--allow-empty", "-m", "first")
	git("-C", main, "worktree", "add", "-q", "--detach", tree)
	require.NoError(t, os.Mkdir(filepath.Join(main, "cmd"), 0o750))
	require.NoError(t, os.Symlink(main, link))

	ctx := context.Background()
	assert.Equal(t, main, repoRoot(ctx, main))
	assert.Equal(t, main, repoRoot(ctx, filepath.Join(main, "cmd")), "a folder inside the repo")
	assert.Equal(t, main, repoRoot(ctx, tree), "a worktree names the main checkout")
	assert.Equal(t, main, repoRoot(ctx, link))
	assert.Equal(t, main, startDir(link), "the link is resolved")
	assert.Empty(t, repoRoot(ctx, base), "no repository")
	sub := filepath.Join(base, "sub")
	require.NoError(t, os.Mkdir(filepath.Join(main, ".git", "modules"), 0o750))
	git("init", "-q", "--separate-git-dir", filepath.Join(main, ".git", "modules", "sub"), sub)
	assert.Empty(t, repoRoot(ctx, sub), "a submodule is not its parent's .git folder")
	assert.Empty(t, startDir(filepath.Join(base, "gone")))
	assert.Empty(t, startDir(""))
}
