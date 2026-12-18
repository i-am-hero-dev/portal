package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/sessionrelay/piext"
)

// A Pi that still runs an older extension (or one that cannot report its
// version) while a newer file is installed is a mismatch; a matching one is not.
func TestPiStaleSessions_RunningOlderThanInstalled(t *testing.T) {
	ext := filepath.Join(t.TempDir(), "iamhero.ts")
	require.NoError(t, os.WriteFile(ext, piext.Rendered(), 0o600))
	v := piext.Version()

	assert.Equal(t, 0, piStaleSessions(ext, []int{v}))
	assert.Equal(t, 1, piStaleSessions(ext, []int{v, v - 1}), "running older than installed")
	assert.Equal(t, 1, piStaleSessions(ext, []int{0}), "extension too old to report a version")
	assert.Equal(t, 0, piStaleSessions(filepath.Join(t.TempDir(), "none.ts"), []int{1}), "nothing installed")
}
