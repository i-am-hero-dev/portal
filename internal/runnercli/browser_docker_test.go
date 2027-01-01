package runnercli

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBrowserCheck_RunIDsDoNotCollide: two runs of these tests, at the same
// time or after a killed one, must not share container or network names.
func TestBrowserCheck_RunIDsDoNotCollide(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		id := uniqueRunID(t)
		assert.False(t, seen[id], id)
		seen[id] = true
	}
}

// uniqueRunID is a run id no other run of these tests shares. The container
// and network names come from the run id, so a fixed id made two overlapping
// runs, or a leftover from a killed one, take each other's names and fail
// ("network name already in use"). The "docker ps" check at the end filters on
// the same id, so it sees only this run's containers. scripts/docker-sweep.sh
// removes what a killed test left, by the pid in the id.
func uniqueRunID(t *testing.T) string {
	t.Helper()
	b := make([]byte, 5)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return "itest-" + strconv.Itoa(os.Getpid()) + "-" + hex.EncodeToString(b)
}
