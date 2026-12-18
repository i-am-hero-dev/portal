//go:build integration

package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// HERO-132: task responses carry the task's web page, so an agent can give
// a person a link.
func TestTaskResponses_HaveWebURL(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	want := `"url":"http://hub.test/t/` + f.workKey + `"`
	for _, tool := range []string{"get_task", "update_task"} {
		text, isErr := f.call(t, tool, map[string]any{keyArg: f.workKey})
		require.False(t, isErr, text)
		assert.Contains(t, text, want, tool)
	}
	text, isErr := f.call(t, "list_tasks", map[string]any{})
	require.False(t, isErr, text)
	assert.Contains(t, text, want, "list_tasks")
}
