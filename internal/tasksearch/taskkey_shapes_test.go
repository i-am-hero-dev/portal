package tasksearch

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A typed key of any generated shape counts as a key, in any case; a bare
// number and plain words do not.
func TestIsKey_EveryGeneratedShape(t *testing.T) {
	for _, q := range []string{"A-1", "a-1", "HERO-520", "ABCDEFGHIJ-7", "abcdefghij12-5"} {
		assert.True(t, isKey(q), q)
	}
	for _, q := range []string{"520", "hero", "HERO-0", "two words-1"} {
		assert.False(t, isKey(q), q)
	}
}
