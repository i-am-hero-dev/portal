//go:build integration

package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// create_task tries every tag: valid ones are set, refused ones are named
// together, and the message says the task exists (HERO-179 review).
func TestMCP_CreateTask_AllValidTagsSetRefusedNamedTogether(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	text, isErr := f.call(t, "create_task", map[string]any{
		"project_key": f.workProjectKey, "title": "tagged",
		"tags": []string{"bad tag!", "home", "also bad!", "errands"},
	})
	require.True(t, isErr, text)
	assert.Contains(t, text, "was created with its other tags")
	assert.Contains(t, text, "bad tag!")
	assert.Contains(t, text, "also bad!")
	key := text[len("task "):]
	key = key[:indexSpace(key)]
	got, isErr := f.call(t, "get_task", map[string]any{keyArg: key})
	require.False(t, isErr, got)
	assert.Contains(t, got, `"key":"home"`, "a valid tag after a refused one is still set")
	assert.Contains(t, got, `"key":"errands"`)
}

func indexSpace(s string) int {
	for i, r := range s {
		if r == ' ' {
			return i
		}
	}
	return len(s)
}
