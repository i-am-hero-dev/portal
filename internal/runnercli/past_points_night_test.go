//go:build night

package runnercli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// changeFile commits a new file on the branch of the repo.
func changeFile(t *testing.T, repo string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(repo, "price.go"), []byte("round"), 0o600))
	run(t, repo, "add", "-A")
	run(t, repo, "commit", "-q", "-m", "a price")
}
