//go:build integration

package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
)

// update_task parent_key moves a task (absent = unchanged, "" = detach),
// refuses a cycle, and leaves a "Parent: A → B" line on the task.
func TestUpdateTask_ParentKeyMovesAndDetaches(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	epicA, err := f.tasks.Create(f.owner, &task.CreateInput{ProjectID: f.workProjectID, Title: "epic A"})
	require.NoError(t, err)
	epicB, err := f.tasks.Create(f.owner, &task.CreateInput{ProjectID: f.workProjectID, Title: "epic B"})
	require.NoError(t, err)
	sub, err := f.tasks.Create(f.owner, &task.CreateInput{ProjectID: f.workProjectID, Title: "step", ParentTaskID: epicA.ID.Hex()})
	require.NoError(t, err)

	text, isErr := f.call(t, "update_task", map[string]any{keyArg: sub.Key, "parent_key": epicB.Key})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"parent_key":"`+epicB.Key+`"`)

	text, isErr = f.call(t, "update_task", map[string]any{keyArg: sub.Key, "title": "renamed"})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"parent_key":"`+epicB.Key+`"`, "no parent_key in the call leaves the parent alone")

	text, isErr = f.call(t, "update_task", map[string]any{keyArg: epicB.Key, "parent_key": sub.Key})
	assert.True(t, isErr, "a task cannot go under its own subtask: "+text)
	assert.Contains(t, text, "own subtask")

	text, isErr = f.call(t, "update_task", map[string]any{keyArg: sub.Key, "parent_key": ""})
	require.False(t, isErr, text)
	assert.NotContains(t, text, `"parent_key"`)

	comments, err := f.comments.ListByTask(f.owner, sub.ID.Hex())
	require.NoError(t, err)
	lines := make([]string, 0, len(comments))
	for _, c := range comments {
		lines = append(lines, c.Body)
	}
	assert.Contains(t, lines, "Parent: "+epicA.Key+" → "+epicB.Key)
	assert.Contains(t, lines, "Parent: "+epicB.Key+" → none")
}

// A move combined with a field that is refused (an unknown dependency, a bad
// source or status, a bad scenario list, an unknown run-scope project) stores nothing: the parent, the history and both epics stay as
// they were.
func TestUpdateTask_RefusedFieldLeavesParentAlone(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	epicA, err := f.tasks.Create(f.owner, &task.CreateInput{ProjectID: f.workProjectID, Title: "epic A"})
	require.NoError(t, err)
	epicB, err := f.tasks.Create(f.owner, &task.CreateInput{ProjectID: f.workProjectID, Title: "epic B"})
	require.NoError(t, err)
	sub, err := f.tasks.Create(f.owner, &task.CreateInput{ProjectID: f.workProjectID, Title: "step", ParentTaskID: epicA.ID.Hex()})
	require.NoError(t, err)
	aBefore, err := f.tasks.GetByID(f.owner, epicA.ID.Hex())
	require.NoError(t, err)
	bBefore, err := f.tasks.GetByID(f.owner, epicB.ID.Hex())
	require.NoError(t, err)

	refused := []map[string]any{
		{keyArg: sub.Key, "parent_key": epicB.Key, "depends_on": []string{"NOPE-999"}},
		{keyArg: sub.Key, "parent_key": epicB.Key, "source": map[string]any{"kind": "meeting", "url": "ftp://bad"}},
		{keyArg: sub.Key, "parent_key": epicB.Key, "status": "no-such-status"},
		{keyArg: sub.Key, "parent_key": epicB.Key, "scenarios": []map[string]any{{"text": "not gherkin"}}},
		{keyArg: sub.Key, "parent_key": epicB.Key, "scenarios": []map[string]any{{"id": "S9", "text": "Scenario: x\n  Given a\n  When b\n  Then c"}}},
		{keyArg: sub.Key, "parent_key": epicB.Key, "run_scope": []map[string]any{{"project": "NOPE"}}},
	}
	for i, args := range refused {
		text, isErr := f.call(t, "update_task", args)
		require.True(t, isErr, "call %d must be refused: %s", i+1, text)
	}

	after, err := f.tasks.GetByID(f.owner, sub.ID.Hex())
	require.NoError(t, err)
	require.NotNil(t, after.ParentTaskID)
	assert.Equal(t, epicA.ID, *after.ParentTaskID, "still under epic A")
	comments, err := f.comments.ListByTask(f.owner, sub.ID.Hex())
	require.NoError(t, err)
	for _, c := range comments {
		assert.NotContains(t, c.Body, "Parent:", "no history line for a refused move")
	}
	aAfter, err := f.tasks.GetByID(f.owner, epicA.ID.Hex())
	require.NoError(t, err)
	bAfter, err := f.tasks.GetByID(f.owner, epicB.ID.Hex())
	require.NoError(t, err)
	assert.Equal(t, aBefore.Status, aAfter.Status)
	assert.Equal(t, bBefore.Status, bAfter.Status)
	assert.Equal(t, aBefore.UpdatedAt, aAfter.UpdatedAt, "epic A untouched")
	assert.Equal(t, bBefore.UpdatedAt, bAfter.UpdatedAt, "epic B untouched")
}
