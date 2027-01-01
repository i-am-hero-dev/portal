package runnercli

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// git moves a new file of the branch along when main renames its folder.
func TestGuardedChanges_FolderRenamedIntoGuarded(t *testing.T) {
	t.Parallel()
	dir := gitRepo(t)
	e := &copyEnv{t: t}
	e.writes(dir, "flows/a.yml", "a long enough text of a workflow to be found as renamed")
	run(t, dir, "checkout", "-q", "-b", "hero/DEMO-1")
	e.writes(dir, "flows/b.yml", "mine")
	run(t, dir, "checkout", "-q", "main")
	run(t, dir, "mv", "flows", ".github")
	run(t, dir, "-c", "user.email=o@example.com", "-c", "user.name=o", "commit", "-q", "-m", "move")
	run(t, dir, "checkout", "-q", "hero/DEMO-1")
	run(t, dir, "-c", "user.email=o@example.com", "-c", "user.name=o", "-c", "merge.directoryRenames=true", "merge", "-q", "--no-edit", "main")
	require.FileExists(t, filepath.Join(dir, ".github", "b.yml"))
	hits, err := guardedChanges(t.Context(), dir, "refs/heads/main", "hero/DEMO-1")
	require.NoError(t, err)
	require.Equal(t, []string{".github/b.yml"}, hits.blocked)
}
