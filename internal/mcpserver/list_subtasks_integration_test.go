//go:build integration

package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
)

// list_tasks filters see subtasks too, with their parent_key: a status
// filter returned [] while only subtasks were in progress (HERO-152 work).
func TestListTasks_FindsSubtasksByStatus(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	sub, err := f.tasks.Create(f.owner, &task.CreateInput{ProjectID: f.workProjectID, Title: "a subtask", ParentTaskID: f.workID})
	require.NoError(t, err)
	text, isErr := f.call(t, "update_task", map[string]any{keyArg: sub.Key, "status": "in_progress"})
	require.False(t, isErr, text)

	text, isErr = f.call(t, "list_tasks", map[string]any{"project_key": f.workProjectKey, "status": "in_progress"})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"key":"`+sub.Key+`"`)
	assert.Contains(t, text, `"parent_key":"`+f.workKey+`"`)
	assert.NotContains(t, text, `"key":"`+f.workKey+`"`, "the todo parent is filtered out")
}
