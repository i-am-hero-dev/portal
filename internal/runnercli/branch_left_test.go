package runnercli

import (
	"os"
	"path/filepath"

	"github.com/stretchr/testify/require"
)

// pushesIgnored: somebody pushes a file that git ignores to a branch.
func (e *copyEnv) pushesIgnored(branch, file string) {
	t := e.t
	t.Helper()
	run(t, e.other, "fetch", "-q", "origin")
	run(t, e.other, "checkout", "-q", "-B", branch, "origin/"+branch)
	require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(e.other, file)), 0o700))
	put(t, filepath.Join(e.other, file), "theirs")
	run(t, e.other, "add", "-f", file)
	run(t, e.other, "-c", "user.email=o@example.com", "-c", "user.name=o", "commit", "-q", "-m", "ignored")
	run(t, e.other, "push", "-q", "origin", branch)
}
