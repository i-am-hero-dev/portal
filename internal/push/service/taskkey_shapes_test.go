package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A notification opens the task of every generated key shape; text that is
// not a key falls back to the home page.
func TestTaskPath_EveryGeneratedKeyShape(t *testing.T) {
	for _, key := range []string{"A-1", "HERO-12", "ABCDEFGHIJ-7", "ABCDEFGHIJ12-5"} {
		assert.Equal(t, "/t/"+key, taskPath(key))
	}
	assert.Equal(t, "/", taskPath("x\"><script>"))
}
