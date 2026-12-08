package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsValidType_AllValues(t *testing.T) {
	validTypesSlice := []string{TypeFeature, TypeBug, TypeRefactor, TypeChore, TypeResearch, TypeDocs}
	for _, v := range validTypesSlice {
		assert.True(t, IsValidType(v), "expected %q to be valid", v)
	}
}

func TestIsValidType_Invalid(t *testing.T) {
	invalidTypes := []string{"", "task", "FEATURE", "Feature", "unknown", "epic"}
	for _, v := range invalidTypes {
		assert.False(t, IsValidType(v), "expected %q to be invalid", v)
	}
}

func TestIsValidPriority_AllValues(t *testing.T) {
	validPrioritiesSlice := []string{PriorityLow, PriorityMedium, PriorityHigh, PriorityCritical}
	for _, v := range validPrioritiesSlice {
		assert.True(t, IsValidPriority(v), "expected %q to be valid", v)
	}
}

func TestIsValidPriority_Invalid(t *testing.T) {
	invalidPriorities := []string{"", "urgent", "CRITICAL", "Critical", "none", "normal"}
	for _, v := range invalidPriorities {
		assert.False(t, IsValidPriority(v), "expected %q to be invalid", v)
	}
}

func TestIsValidStatus_AllValues(t *testing.T) {
	validStatusesSlice := []string{StatusTodo, StatusInProgress, StatusDone}
	for _, v := range validStatusesSlice {
		assert.True(t, IsValidStatus(v), "expected %q to be valid", v)
	}
}

func TestIsValidStatus_Invalid(t *testing.T) {
	invalidStatuses := []string{"", "open", "closed", "DONE", "Done", "pending"}
	for _, v := range invalidStatuses {
		assert.False(t, IsValidStatus(v), "expected %q to be invalid", v)
	}
}
