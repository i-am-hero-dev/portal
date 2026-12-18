//go:build integration

package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// get_task with comments:true returns the task's comments newest first,
// without a claim, honours comments_limit, rejects a bad limit, and never
// opens a task outside the token's area (HERO-172).
func TestMCP_GetTaskComments(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	for _, body := range []string{"first note", "plan review"} {
		text, isErr := f.call(t, "comment_task", map[string]any{keyArg: f.workKey, "body": body, "type": "review"})
		require.False(t, isErr, text)
	}

	text, isErr := f.call(t, "get_task", map[string]any{keyArg: f.workKey})
	require.False(t, isErr, text)
	assert.NotContains(t, text, "plan review", "comments are off by default")

	text, isErr = f.call(t, "get_task", map[string]any{keyArg: f.workKey, "comments": true})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"type":"review"`)
	assert.Contains(t, text, `"by":"work agent"`)
	newest, oldest := strings.Index(text, "plan review"), strings.Index(text, "first note")
	require.True(t, newest >= 0 && oldest >= 0, text)
	assert.Less(t, newest, oldest, "newest first")

	text, isErr = f.call(t, "get_task", map[string]any{keyArg: f.workKey, "comments": true, "comments_limit": 1})
	require.False(t, isErr, text)
	assert.Contains(t, text, "plan review")
	assert.NotContains(t, text, "first note")

	text, isErr = f.call(t, "get_task", map[string]any{keyArg: f.workKey, "comments": true, "comments_limit": 101})
	assert.True(t, isErr, text)
	assert.Contains(t, text, "comments_limit")

	text, isErr = f.call(t, "get_task", map[string]any{keyArg: f.homeKey, "comments": true})
	assert.True(t, isErr, "a task outside the area stays closed: "+text)
}
