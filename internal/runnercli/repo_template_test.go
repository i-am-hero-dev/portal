package runnercli

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// repoTemplate is a folder with git repos that many tests start from. It is
// made once: a new repo takes several git processes, a copy takes none.
type repoTemplate struct {
	once  sync.Once
	dir   string
	build func(t *testing.T, dir string)
}

// copyTo puts a copy of the template into dir, which must be empty or missing.
func (r *repoTemplate) copyTo(t *testing.T, dir string) {
	t.Helper()
	r.once.Do(func() {
		made, err := os.MkdirTemp("", "iamhero-repo-") // outlives the test that is first
		require.NoError(t, err)
		r.build(t, made)
		r.dir = made
	})
	require.NotEmpty(t, r.dir, "the template was not built, see the first test that needed it")
	require.NoError(t, os.CopyFS(dir, os.DirFS(r.dir)))
}

// plainRepo is a checkout with one commit on main.
var plainRepo = repoTemplate{build: func(t *testing.T, dir string) {
	for _, a := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.email", "t@example.com"},
		{"config", "user.name", "t"},
		{"remote", "add", "origin", "git@github.com:alice/portal.git"},
		{"commit", "-q", "--allow-empty", "-m", "init"},
	} {
		run(t, dir, a...)
	}
}}

// remoteAndClone is the bare repo alice/portal.git with main and the branch of
// another task, and a clone of it in other. The clone's origin is the
// template's: point it at the copy.
var remoteAndClone = repoTemplate{build: func(t *testing.T, dir string) {
	github, other := filepath.Join(dir, "alice", "portal.git"), filepath.Join(dir, "other")
	require.NoError(t, os.MkdirAll(github, 0o700))
	run(t, github, "init", "-q", "--bare", "-b", "main")
	run(t, dir, "clone", "-q", github, other)
	run(t, other, "checkout", "-q", "-B", "main")
	commitNamed(t, other, "README")
	run(t, other, "checkout", "-q", "-b", "hero/DEMO-99")
	commitNamed(t, other, "elsewhere.txt")
	run(t, other, "checkout", "-q", "main")
	run(t, other, "push", "-q", "origin", "main", "hero/DEMO-99")
}}

// removeTemplates is for the end of TestMain.
func removeTemplates() {
	for _, r := range []*repoTemplate{&plainRepo, &remoteAndClone} {
		if r.dir != "" {
			_ = os.RemoveAll(r.dir)
		}
	}
}

// commitNamed commits a file whose text is its name and returns the commit.
func commitNamed(t *testing.T, dir, file string) string {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(file), 0o600))
	run(t, dir, "add", file)
	run(t, dir, "-c", "user.email=a@example.com", "-c", "user.name=a", "commit", "-q", "-m", "add "+file)
	return run(t, dir, "rev-parse", "HEAD")
}
