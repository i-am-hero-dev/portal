package activities

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func readTestdata(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	require.NoError(t, err)
	return string(data)
}

func TestParsePlan_ValidJSON(t *testing.T) {
	raw := readTestdata(t, "valid_plan.json")
	plan, err := ParsePlanResponse(raw, "task-1")
	require.NoError(t, err)
	assert.Equal(t, 5, plan.SubtaskCount)
	assert.Equal(t, "Setup data models", plan.Subtasks[0].Title)
	assert.Equal(t, "medium", plan.TotalComplexity)
}

func TestParsePlan_MarkdownWrapped_ExtractsJSON(t *testing.T) {
	raw := readTestdata(t, "markdown_wrapped.json")
	plan, err := ParsePlanResponse(raw, "task-2")
	require.NoError(t, err)
	assert.Equal(t, 1, plan.SubtaskCount)
	assert.Equal(t, "Implement feature", plan.Subtasks[0].Title)
}

func TestParsePlan_MalformedJSON_Error(t *testing.T) {
	raw := readTestdata(t, "malformed_json.json")
	_, err := ParsePlanResponse(raw, "task-3")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "parse LLM plan response")
}

func TestParsePlan_Overflow_TruncatesTo10(t *testing.T) {
	raw := readTestdata(t, "overflow_plan.json")
	plan, err := ParsePlanResponse(raw, "task-4")
	require.NoError(t, err)
	assert.Equal(t, 10, plan.SubtaskCount)
	assert.Len(t, plan.Subtasks, 10)
}

func TestParsePlan_CircularDeps_Error(t *testing.T) {
	raw := readTestdata(t, "circular_deps.json")
	_, err := ParsePlanResponse(raw, "task-5")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "dependency validation")
}

func TestParsePlan_SanitizesHTML(t *testing.T) {
	raw := `{"subtasks":[{"order":1,"title":"<script>alert('xss')</script>Clean title","description":"Desc","complexity":"low","dependsOn":[],"fileOwnership":[],"rationale":"R"}],"totalComplexity":"low","estimatedEffort":"1h"}`
	plan, err := ParsePlanResponse(raw, "task-6")
	require.NoError(t, err)
	assert.NotContains(t, plan.Subtasks[0].Title, "<script>")
	assert.Contains(t, plan.Subtasks[0].Title, "Clean title")
}

func TestParsePlan_AutoAssignsOrder(t *testing.T) {
	raw := `{"subtasks":[{"title":"First","description":"D","complexity":"low","dependsOn":[],"fileOwnership":[],"rationale":"R"},{"title":"Second","description":"D","complexity":"low","dependsOn":[],"fileOwnership":[],"rationale":"R"}],"totalComplexity":"low","estimatedEffort":"1h"}`
	plan, err := ParsePlanResponse(raw, "task-7")
	require.NoError(t, err)
	assert.Equal(t, 1, plan.Subtasks[0].Order)
	assert.Equal(t, 2, plan.Subtasks[1].Order)
}
