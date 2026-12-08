package version

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestInfo(t *testing.T) {
	info := Info()
	assert.Equal(t, "unknown", info["gitBranch"])
	assert.Equal(t, "unknown", info["gitCommit"])
	assert.Equal(t, "unknown", info["buildDate"])
}
