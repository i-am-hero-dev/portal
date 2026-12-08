package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func st(order int, deps ...int) PlanSubtask {
	return PlanSubtask{
		Order:      order,
		Title:      "Subtask",
		Complexity: ComplexityLow,
		DependsOn:  deps,
		Rationale:  "test",
	}
}

func TestValidate_NoDeps_Valid(t *testing.T) {
	subtasks := []PlanSubtask{st(1), st(2), st(3)}
	err := ValidateDependencies(subtasks)
	require.NoError(t, err)
}

func TestValidate_LinearChain_Valid(t *testing.T) {
	subtasks := []PlanSubtask{st(1), st(2, 1), st(3, 2)}
	err := ValidateDependencies(subtasks)
	require.NoError(t, err)
}

func TestValidate_DiamondDeps_Valid(t *testing.T) {
	subtasks := []PlanSubtask{st(1), st(2, 1), st(3, 1), st(4, 2, 3)}
	err := ValidateDependencies(subtasks)
	require.NoError(t, err)
}

func TestValidate_SelfReference_Error(t *testing.T) {
	subtasks := []PlanSubtask{st(1), {Order: 2, Title: "S", Complexity: ComplexityLow, DependsOn: []int{2}, Rationale: "r"}}
	err := ValidateDependencies(subtasks)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "self-dependency")
}

func TestValidate_CircularDeps_Error(t *testing.T) {
	subtasks := []PlanSubtask{
		{Order: 1, Title: "A", Complexity: ComplexityLow, DependsOn: []int{3}, Rationale: "r"},
		{Order: 2, Title: "B", Complexity: ComplexityLow, Rationale: "r"},
		{Order: 3, Title: "C", Complexity: ComplexityLow, DependsOn: []int{1}, Rationale: "r"},
	}
	err := ValidateDependencies(subtasks)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "forward reference")
}

func TestValidate_ForwardReference_Error(t *testing.T) {
	subtasks := []PlanSubtask{st(1, 2), st(2)}
	err := ValidateDependencies(subtasks)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "forward reference")
}

func TestValidate_InvalidReference_Error(t *testing.T) {
	subtasks := []PlanSubtask{st(1), st(2, 99)}
	err := ValidateDependencies(subtasks)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "non-existent")
}

func TestTopologicalSort_ReturnsCorrectOrder(t *testing.T) {
	subtasks := []PlanSubtask{st(3, 1, 2), st(1), st(2, 1)}
	sorted, err := TopologicalSort(subtasks)
	require.NoError(t, err)
	require.Len(t, sorted, 3)

	assert.Equal(t, 1, sorted[0].Order)
	assert.Equal(t, 2, sorted[1].Order)
	assert.Equal(t, 3, sorted[2].Order)
}
