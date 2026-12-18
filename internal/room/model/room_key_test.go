package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ParseRoom takes every generated key shape, with or without "#" and in any
// case, and refuses everything that is not a project or task key.
func TestParseRoom_EveryGeneratedKeyShape(t *testing.T) {
	for _, key := range []string{"A", "HERO", "ABCDEFGHIJ12", "ABCDEFGHIJX"} {
		ref, err := ParseRoom("#" + key)
		require.NoError(t, err, key)
		assert.Equal(t, Ref{Name: key, ProjectKey: key}, ref)
		ref, err = ParseRoom(" " + key + "-7 ")
		require.NoError(t, err, key)
		assert.Equal(t, Ref{Name: key + "-7", ProjectKey: key, IsTask: true}, ref)
	}
	ref, err := ParseRoom("#hero-478")
	require.NoError(t, err)
	assert.Equal(t, "HERO-478", ref.Name)
	for _, bad := range []string{"", "#", "HERO-", "HERO-0", "HERO-1-2", "ABCDEFGHIJK", "1HERO", "HERO 1", "##HERO"} {
		_, err := ParseRoom(bad)
		assert.Error(t, err, bad)
	}
}
