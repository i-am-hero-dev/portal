//go:build integration

package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// review_task stores structured reviews; get_task returns every one of
// them, newest first, without asking for comments; back moves a task in
// review to in_progress (HERO-225).
func TestMCP_ReviewTask_SeveralReviewsInGetTask(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	for _, st := range []string{"in_progress", "review"} {
		text, isErr := f.call(t, "update_task", map[string]any{keyArg: f.workKey, "status": st})
		require.False(t, isErr, text)
	}

	text, isErr := f.call(t, "review_task", map[string]any{keyArg: f.workKey, "verdict": "back", "summary": "no points"})
	require.True(t, isErr, "back without points is refused: "+text)
	assert.Contains(t, text, "at least one point")

	text, isErr = f.call(t, "review_task", map[string]any{
		keyArg: f.workKey, "verdict": "back", "summary": "two problems on the phone",
		"points": []map[string]any{
			{"severity": "blocker", "where": "runners at 390px", "what": "Remove overlaps the path", "fix": "own row"},
			{"severity": "nit", "what": "typo in the hint"},
		},
		"checked": []string{"prod 390 light"}, "not_checked": []string{"iPhone"},
	})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"status":"in_progress"`, "back sends it back to work")

	text, isErr = f.call(t, "review_task", map[string]any{keyArg: f.workKey, "verdict": "ok", "summary": "fixed, looks right"})
	require.False(t, isErr, text)

	text, isErr = f.call(t, "get_task", map[string]any{keyArg: f.workKey})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"reviews":[`)
	newest, older := strings.Index(text, "fixed, looks right"), strings.Index(text, "two problems on the phone")
	require.True(t, newest >= 0 && older >= 0, text)
	assert.Less(t, newest, older, "both reviews, newest first")
	assert.Contains(t, text, `"severity":"blocker"`)
	assert.Contains(t, text, `"where":"runners at 390px"`)
	assert.Contains(t, text, `"not_checked":["iPhone"]`)
	assert.Contains(t, text, `"by":"work agent"`)

	text, isErr = f.call(t, "review_task", map[string]any{keyArg: f.workKey, "verdict": "maybe", "summary": "x"})
	assert.True(t, isErr, text)
	text, isErr = f.call(t, "review_task", map[string]any{keyArg: f.homeKey, "verdict": "ok", "summary": "x"})
	assert.True(t, isErr, "a task outside the area stays closed: "+text)
}
