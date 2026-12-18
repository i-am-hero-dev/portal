//go:build integration

package mcpserver_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// HERO-139: create_task takes scenarios, get_task returns them, and once the
// agent claims the task it can no longer change or remove them; it may still
// add one.
func TestScenarios_ClaimHolderAddsButCannotChangeThem(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	text, isErr := f.call(t, "create_task", map[string]any{
		"project_key": f.workProjectKey, "title": "with scenarios",
		"scenarios": []string{"@ui\nScenario: phone\nThen nothing scrolls sideways", "Scenario: manual\nThen the owner is happy"},
	})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"id":"S1","tag":"ui"`)
	assert.Contains(t, text, `"id":"S2","tag":"manual"`)
	var out struct {
		Task struct {
			Key string `json:"key"`
		} `json:"task"`
	}
	require.NoError(t, json.Unmarshal([]byte(text), &out))
	key := out.Task.Key
	require.NotEmpty(t, key)

	text, isErr = f.call(t, "create_task", map[string]any{"project_key": f.workProjectKey, "title": "bad", "scenarios": []string{"Scenario: no then"}})
	require.True(t, isErr)
	assert.Contains(t, text, "was created, but its scenarios were refused")

	text, isErr = f.call(t, "update_task", map[string]any{keyArg: key, "scenarios": []map[string]string{{"id": "S1", "text": "@ui\nScenario: phone\nThen nothing scrolls sideways at 390px"}}})
	require.False(t, isErr, text, "before a claim the author edits")
	assert.NotContains(t, text, `"id":"S2"`, "S2 left the list")

	text, isErr = f.call(t, "claim_task", map[string]any{keyArg: key})
	require.False(t, isErr, text)
	text, isErr = f.call(t, "update_task", map[string]any{keyArg: key, "scenarios": []map[string]string{}})
	require.True(t, isErr)
	assert.Contains(t, text, "you held this task's claim")
	assert.Contains(t, text, "S1 would be removed")
	text, isErr = f.call(t, "update_task", map[string]any{keyArg: key, "scenarios": []map[string]string{
		{"id": "S1", "text": "@ui\nScenario: phone\nThen nothing scrolls sideways"},
	}})
	require.True(t, isErr)
	assert.Contains(t, text, "S1 would change")

	text, isErr = f.call(t, "update_task", map[string]any{keyArg: key, "scenarios": []map[string]string{
		{"id": "S1", "text": "@ui\nScenario: phone\nThen nothing scrolls sideways at 390px"},
		{"text": "@command\nScenario: tests\nWhen go test ./... is run\nThen it passes\nexpect: \"ok\""},
	}})
	require.False(t, isErr, text, "the claim holder may add")
	text, _ = f.call(t, "get_task", map[string]any{keyArg: key})
	assert.Contains(t, text, "at 390px", "S1 is unchanged")
	assert.Contains(t, text, `"id":"S3"`, "the added scenario is there")
}
