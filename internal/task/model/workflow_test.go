package model_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

func TestDefaultWorkflow_HasAllStatuses(t *testing.T) {
	wf := model.DefaultWorkflow()

	require.Len(t, wf.Statuses, 4)
	assert.True(t, wf.HasStatus(model.StatusTodo))
	assert.True(t, wf.HasStatus(model.StatusInProgress))
	assert.True(t, wf.HasStatus(model.StatusReview))
	assert.True(t, wf.HasStatus(model.StatusDone))
}

func TestDefaultWorkflow_ValidTransitions(t *testing.T) {
	wf := model.DefaultWorkflow()

	// Valid transitions.
	assert.True(t, wf.IsValidTransition("todo", "in_progress"))
	assert.True(t, wf.IsValidTransition("in_progress", "review"))
	assert.True(t, wf.IsValidTransition("review", "done"))
	assert.True(t, wf.IsValidTransition("in_progress", "todo"))
	assert.True(t, wf.IsValidTransition("review", "in_progress"))
	assert.True(t, wf.IsValidTransition("done", "review"))

	// Invalid transitions.
	assert.False(t, wf.IsValidTransition("todo", "done"), "todo -> done should not be valid")
	assert.False(t, wf.IsValidTransition("todo", "review"), "todo -> review should not be valid")
	assert.False(t, wf.IsValidTransition("done", "todo"), "done -> todo should not be valid")
}

func TestStatusWorkflow_IsValidTransition_Valid(t *testing.T) {
	wf := &model.StatusWorkflow{
		Statuses:    []string{"a", "b", "c"},
		Transitions: map[string][]string{"a": {"b"}, "b": {"c"}},
	}

	assert.True(t, wf.IsValidTransition("a", "b"))
	assert.True(t, wf.IsValidTransition("b", "c"))
}

func TestStatusWorkflow_IsValidTransition_Invalid(t *testing.T) {
	wf := &model.StatusWorkflow{
		Statuses:    []string{"a", "b", "c"},
		Transitions: map[string][]string{"a": {"b"}, "b": {"c"}},
	}

	assert.False(t, wf.IsValidTransition("a", "c"))
	assert.False(t, wf.IsValidTransition("c", "a"))
}

func TestStatusWorkflow_IsValidTransition_UnknownFrom(t *testing.T) {
	wf := &model.StatusWorkflow{
		Statuses:    []string{"a", "b"},
		Transitions: map[string][]string{"a": {"b"}},
	}

	assert.False(t, wf.IsValidTransition("unknown", "b"))
}

func TestStatusWorkflow_HasStatus(t *testing.T) {
	wf := &model.StatusWorkflow{
		Statuses: []string{"open", "closed"},
	}

	assert.True(t, wf.HasStatus("open"))
	assert.True(t, wf.HasStatus("closed"))
	assert.False(t, wf.HasStatus("pending"))
}

func TestStatusWorkflow_Validate_MinStatuses(t *testing.T) {
	wf := &model.StatusWorkflow{
		Statuses: []string{"only_one"},
	}

	err := wf.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "at least 2 statuses")
}

func TestStatusWorkflow_Validate_EmptyStatusName(t *testing.T) {
	wf := &model.StatusWorkflow{
		Statuses: []string{"a", ""},
	}

	err := wf.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "must not be empty")
}

func TestStatusWorkflow_Validate_HoldIsBuiltIn(t *testing.T) {
	wf := &model.StatusWorkflow{Statuses: []string{"todo", "hold", "done"}}
	require.ErrorContains(t, wf.Validate(), "cannot have the status")
}

func TestStatusWorkflow_Validate_DuplicateStatuses(t *testing.T) {
	wf := &model.StatusWorkflow{
		Statuses: []string{"a", "b", "a"},
	}

	err := wf.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "duplicate status")
}

func TestStatusWorkflow_Validate_InvalidTransitionTarget(t *testing.T) {
	wf := &model.StatusWorkflow{
		Statuses:    []string{"a", "b"},
		Transitions: map[string][]string{"a": {"nonexistent"}},
	}

	err := wf.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not in statuses list")
}

func TestStatusWorkflow_Validate_Valid(t *testing.T) {
	wf := model.DefaultWorkflow()
	require.NoError(t, wf.Validate())
}

func TestStatusWorkflow_Validate_InvalidTransitionSource(t *testing.T) {
	wf := &model.StatusWorkflow{
		Statuses:    []string{"a", "b"},
		Transitions: map[string][]string{"a": {"b"}, "ghost": {"a"}},
	}

	err := wf.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not in statuses list")
}

func TestStatusWorkflow_Validate_SelfTransition(t *testing.T) {
	wf := &model.StatusWorkflow{
		Statuses:    []string{"a", "b"},
		Transitions: map[string][]string{"a": {"a"}},
	}

	err := wf.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "self-transition not allowed")
}

func TestStatusWorkflow_Validate_DuplicateTransitionTarget(t *testing.T) {
	wf := &model.StatusWorkflow{
		Statuses:    []string{"a", "b"},
		Transitions: map[string][]string{"a": {"b", "b"}},
	}

	err := wf.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "duplicate transition")
}
