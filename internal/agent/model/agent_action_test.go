package model_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/agent/model"
)

func TestIsValidActionType_ValidTypes(t *testing.T) {
	tests := []struct {
		name       string
		actionType model.ActionType
	}{
		{"suggestion", model.ActionSuggestion},
		{"analysis", model.ActionAnalysis},
		{"context-recovery", model.ActionContextRecovery},
		{"planning", model.ActionPlanning},
		{"stale-detection", model.ActionStaleDetection},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.True(t, model.IsValidActionType(tt.actionType))
		})
	}
}

func TestIsValidActionType_InvalidTypes(t *testing.T) {
	tests := []struct {
		name       string
		actionType model.ActionType
	}{
		{"empty", ""},
		{"unknown", "unknown"},
		{"uppercase", "SUGGESTION"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.False(t, model.IsValidActionType(tt.actionType))
		})
	}
}

func TestIsValidUserDecision_ValidDecisions(t *testing.T) {
	tests := []struct {
		name     string
		decision model.UserDecision
	}{
		{"approved", model.DecisionApproved},
		{"modified", model.DecisionModified},
		{"dismissed", model.DecisionDismissed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.True(t, model.IsValidUserDecision(tt.decision))
		})
	}
}

func TestIsValidUserDecision_InvalidDecisions(t *testing.T) {
	tests := []struct {
		name     string
		decision model.UserDecision
	}{
		{"empty", ""},
		{"unknown", "rejected"},
		{"uppercase", "APPROVED"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.False(t, model.IsValidUserDecision(tt.decision))
		})
	}
}

func TestIsValidCompletionStatus_TerminalStatuses(t *testing.T) {
	assert.True(t, model.IsValidCompletionStatus(model.StatusSuccess))
	assert.True(t, model.IsValidCompletionStatus(model.StatusFailure))
}

func TestIsValidCompletionStatus_NonTerminalStatuses(t *testing.T) {
	assert.False(t, model.IsValidCompletionStatus(model.StatusRunning))
	assert.False(t, model.IsValidCompletionStatus(""))
	assert.False(t, model.IsValidCompletionStatus("unknown"))
}
