//go:build integration

package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// After /mcp reconnect the client holds a new token. The same person must
// still release the claim the old token took, but not take it over.
func TestMCP_ClaimReleasableAfterTokenChange(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)

	text, isErr := f.call(t, "claim_task", map[string]any{keyArg: f.workKey, "ttl_minutes": 60})
	require.False(t, isErr, text)
	assert.Contains(t, text, "claim_until")

	*f.token = "tok-after-reconnect"

	text, isErr = f.call(t, "claim_task", map[string]any{keyArg: f.workKey, "ttl_minutes": 60})
	require.True(t, isErr, "another token of the same person must not take the claim: "+text)
	assert.Contains(t, text, "claimed by another")

	*f.token = "tok-third"
	text, isErr = f.call(t, "release_task", map[string]any{keyArg: f.workKey})
	require.False(t, isErr, "same person releases with another token of theirs: "+text)
	assert.NotContains(t, text, "claim_until")

	text, isErr = f.call(t, "release_task", map[string]any{keyArg: f.workKey})
	assert.True(t, isErr, "releasing an unclaimed task is still an error")
	assert.Contains(t, text, "do not hold the claim")
}

// HERO-130: claiming a todo task moves it to in_progress; a task in
// another status keeps it.
func TestMCP_ClaimStartsATodoTask(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	text, isErr := f.call(t, "claim_task", map[string]any{keyArg: f.workKey})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"status":"in_progress"`)
	assert.Contains(t, text, `"from":"todo","to":"in_progress"`)

	_, isErr = f.call(t, "update_task", map[string]any{keyArg: f.workKey, "status": "review"})
	require.False(t, isErr)
	_, isErr = f.call(t, "release_task", map[string]any{keyArg: f.workKey})
	require.False(t, isErr)
	text, isErr = f.call(t, "claim_task", map[string]any{keyArg: f.workKey})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"status":"review"`, "only todo is moved")
}
