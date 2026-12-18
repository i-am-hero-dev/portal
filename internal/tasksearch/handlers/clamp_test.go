package handlers

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/tasksearch"
)

func TestClamp_CutsALongQueryToTheServiceLimit(t *testing.T) {
	long := strings.Repeat("é", tasksearch.MaxQueryRunes+50)
	assert.Len(t, []rune(clamp(long)), tasksearch.MaxQueryRunes)
	assert.Equal(t, "short", clamp("short"))
}
