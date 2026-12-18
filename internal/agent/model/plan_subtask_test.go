package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

func validPlan() *GeneratedPlan {
	return &GeneratedPlan{
		TaskID:       "task-1",
		SubtaskCount: 3,
		Subtasks: []PlanSubtask{
			{Order: 1, Title: "Setup models", Complexity: ComplexityLow, Rationale: "Foundation"},
			{Order: 2, Title: "Implement service", Complexity: ComplexityMedium, DependsOn: []int{1}, Rationale: "Business logic"},
			{Order: 3, Title: "Add handlers", Complexity: ComplexityHigh, DependsOn: []int{1, 2}, Rationale: "API layer"},
		},
		TotalComplexity: "medium",
		EstimatedEffort: "2-3 days",
		GeneratedAt:     utc.Now(),
	}
}

func TestGeneratedPlan_Validate_Valid(t *testing.T) {
	plan := validPlan()
	err := plan.Validate()
	require.NoError(t, err)
}

func TestGeneratedPlan_Validate_EmptyTitle_Error(t *testing.T) {
	plan := validPlan()
	plan.Subtasks[1].Title = ""

	err := plan.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "title is required")
}

func TestGeneratedPlan_Validate_InvalidComplexity_Error(t *testing.T) {
	plan := validPlan()
	plan.Subtasks[0].Complexity = "extreme"

	err := plan.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid complexity")
}

func TestGeneratedPlan_Validate_CircularDeps_Error(t *testing.T) {
	// Forward dependency simulates a cycle: subtask 1 depends on subtask 2,
	// but subtask 2 has higher order — this is caught as a forward reference.
	plan := &GeneratedPlan{
		TaskID:       "task-1",
		SubtaskCount: 2,
		Subtasks: []PlanSubtask{
			{Order: 1, Title: "A", Complexity: ComplexityLow, DependsOn: []int{2}, Rationale: "R"},
			{Order: 2, Title: "B", Complexity: ComplexityLow, DependsOn: []int{1}, Rationale: "R"},
		},
		GeneratedAt: utc.Now(),
	}

	err := plan.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "forward reference")
}

func TestGeneratedPlan_Validate_SelfDependency_Error(t *testing.T) {
	plan := validPlan()
	plan.Subtasks[1].DependsOn = []int{2} // depends on itself (order 2)

	err := plan.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "self-dependency")
}

func TestGeneratedPlan_Validate_DependsOnFutureOrder_Error(t *testing.T) {
	plan := validPlan()
	plan.Subtasks[0].DependsOn = []int{3} // order 1 depends on order 3

	err := plan.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "forward reference")
}
