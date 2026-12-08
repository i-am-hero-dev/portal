//go:build integration

package mcpserver_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// HERO-142: handing over with unanswered scenarios is a soft stop that
// hand_over_anyway overrides; answering them lets the task through.
func TestHandOver_UnreportedScenariosAskFirst(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	text, isErr := f.call(t, "create_task", map[string]any{
		"project_key": f.workProjectKey, "title": "hand over",
		"scenarios": []string{"Scenario: a\nThen x", "Scenario: b\nThen y", "@prod\nScenario: up\nThen GET https://iamhero.dev/healthz\nexpect status 200"},
	})
	require.False(t, isErr, text)
	var out struct {
		Task struct {
			Key string `json:"key"`
		} `json:"task"`
	}
	require.NoError(t, json.Unmarshal([]byte(text), &out))
	key := out.Task.Key
	_, isErr = f.call(t, "update_task", map[string]any{keyArg: key, "status": "in_progress"})
	require.False(t, isErr)

	text, isErr = f.call(t, "update_task", map[string]any{keyArg: key, "status": "review"})
	require.True(t, isErr)
	assert.Contains(t, text, "2 scenario(s) not reported: S1, S2", "@prod S3 is not the agent's to answer")

	text, isErr = f.call(t, "report_progress", map[string]any{keyArg: key, "summary": "half", "state": "ready_for_review",
		"scenarios": []map[string]any{{"id": "S1", "result": "pass", "evidence_kind": "reasoning", "evidence": "read the handler"}}})
	require.False(t, isErr, text)
	assert.Contains(t, text, "1 scenario(s) not reported: S2")
	assert.Contains(t, text, `"status":"in_progress"`)

	text, isErr = f.call(t, "report_progress", map[string]any{keyArg: key, "summary": "all", "state": "ready_for_review",
		"scenarios": []map[string]any{
			{"id": "S1", "result": "pass", "evidence_kind": "reasoning", "evidence": "read the handler"},
			{"id": "S2", "result": "not_run", "evidence_kind": "none", "note": "needs the owner"},
		}})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"status":"review"`)

	text, isErr = f.call(t, "update_task", map[string]any{keyArg: key, "status": "in_progress"})
	require.False(t, isErr, text)
	_, _ = f.call(t, "report_progress", map[string]any{keyArg: key, "summary": "none answered"})
	text, isErr = f.call(t, "update_task", map[string]any{keyArg: key, "status": "review", "hand_over_anyway": true})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"status":"review"`)
}
