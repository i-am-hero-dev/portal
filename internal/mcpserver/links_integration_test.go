//go:build integration

package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// links go in through create_task / update_task and come back from get_task;
// unsafe schemes are rejected; [] clears; omitting keeps.
func TestMCP_TaskLinks(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	obsidian := "obsidian://open?vault=Notes&file=meetings%2F2026-11-26"
	jsonObsidian := "vault=Notes\\u0026file=meetings%2F2026-11-26" // Go JSON escapes "&"

	text, isErr := f.call(t, "create_task", map[string]any{
		"project_key": "WORK", "title": "from a meeting",
		"links": []map[string]any{{"kind": "transcript", "title": "Standup", "url": obsidian, "note": "see 12:40"}},
	})
	require.False(t, isErr, text)
	assert.Contains(t, text, jsonObsidian)

	text, isErr = f.call(t, "update_task", map[string]any{keyArg: f.workKey, "links": []map[string]any{
		{"kind": "pr", "title": "Fix redirect", "url": "https://github.com/acme/app/pull/42"},
		{"kind": "transcript", "url": obsidian},
	}})
	require.False(t, isErr, text)

	text, isErr = f.call(t, "get_task", map[string]any{keyArg: f.workKey})
	require.False(t, isErr, text)
	assert.Contains(t, text, "https://github.com/acme/app/pull/42")
	assert.Contains(t, text, jsonObsidian)

	text, isErr = f.call(t, "update_task", map[string]any{keyArg: f.workKey, "links": []map[string]any{{"url": "JavaScript:alert(1)"}}})
	assert.True(t, isErr, text)
	assert.Contains(t, text, "https://")

	text, isErr = f.call(t, "update_task", map[string]any{keyArg: f.workKey, "title": "renamed"})
	require.False(t, isErr, text)
	assert.Contains(t, text, "pull/42", "omitted links stay")

	text, isErr = f.call(t, "update_task", map[string]any{keyArg: f.workKey, "links": []map[string]any{}})
	require.False(t, isErr, text)
	assert.NotContains(t, text, "pull/42", "[] clears")
}

// list_tasks_by_link finds the Work tasks sharing a link (URL
// compared normalised) and never the Home task that has the same link.
func TestMCP_ListTasksByLink(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	meeting := "obsidian://open?vault=Notes&file=meetings%2F2026-11-26"
	f.setLinks(t, f.workKey, meeting)
	f.setLinks(t, f.homeKey, meeting)
	text, isErr := f.call(t, "create_task", map[string]any{
		"project_key": "WORK", "title": "second",
		"links": []map[string]any{{"url": "obsidian://open?file=Meetings%2F2026-11-26.md&vault=notes"}},
	})
	require.False(t, isErr, text)

	text, isErr = f.call(t, "list_tasks_by_link", map[string]any{"url": meeting + "#12:40"})
	require.False(t, isErr, text)
	assert.Contains(t, text, f.workKey)
	assert.Contains(t, text, "second")
	assert.NotContains(t, text, f.homeKey, "a Work token does not see the Home task")

	text, isErr = f.call(t, "list_tasks_by_link", map[string]any{"url": "javascript:alert(1)"})
	assert.True(t, isErr, text)
	text, isErr = f.call(t, "list_tasks_by_link", map[string]any{"url": "https://example.com/nobody"})
	require.False(t, isErr, text)
	assert.NotContains(t, text, f.workKey)
}

// setLinks gives a task one link as its owner (the Home task is out of the
// token's reach, so the fixture writes through the service).
func (f *fixture) setLinks(t *testing.T, key, url string) {
	t.Helper()
	tk, err := f.tasks.GetByKey(f.owner, key)
	require.NoError(t, err)
	links := []taskmodel.Link{{URL: url}}
	_, err = f.tasks.Update(f.owner, tk.ID.Hex(), &task.UpdateInput{Links: &links})
	require.NoError(t, err)
}

// source goes in through create_task / update_task and comes back from
// get_task with the offset spelled hh:mm:ss; bad input is a readable error;
// omitting keeps it, clear_source removes it.
func TestMCP_TaskSource(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	src := map[string]any{
		"kind": "meeting", "title": "Backstage sync", "at": "2026-11-26", "offset": "1h13m15s",
		"quote": "we must move the cron to Temporal", "url": "obsidian://open?vault=Notes&file=meetings%2F2026-11-26",
	}
	text, isErr := f.call(t, "create_task", map[string]any{"project_key": "WORK", "title": "from a meeting", "source": src})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"offset":"01:13:15"`)
	assert.Contains(t, text, "move the cron to Temporal")

	text, isErr = f.call(t, "get_task", map[string]any{keyArg: f.workKey})
	require.False(t, isErr, text)
	assert.NotContains(t, text, `"source"`, "a task without a source has none")

	text, isErr = f.call(t, "update_task", map[string]any{keyArg: f.workKey, "source": src})
	require.False(t, isErr, text)
	text, isErr = f.call(t, "get_task", map[string]any{keyArg: f.workKey})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"at":"2026-11-26"`)
	assert.Contains(t, text, `"title":"Backstage sync"`)

	for _, bad := range []map[string]any{
		{"title": "x", "url": "javascript:alert(1)"},
		{"title": "x", "url": "JAVASCRIPT:alert(1)"},
		{"title": "x", "offset": "soon"},
		{"title": "x", "at": "yesterday"},
		{"kind": "tweet", "title": "x"},
	} {
		text, isErr = f.call(t, "update_task", map[string]any{keyArg: f.workKey, "source": bad})
		assert.True(t, isErr, text)
	}

	text, isErr = f.call(t, "update_task", map[string]any{keyArg: f.workKey, "title": "renamed"})
	require.False(t, isErr, text)
	assert.Contains(t, text, "Backstage sync", "omitted source stays")

	text, isErr = f.call(t, "update_task", map[string]any{keyArg: f.workKey, "clear_source": true})
	require.False(t, isErr, text)
	assert.NotContains(t, text, "Backstage sync", "clear_source removes it")
}
