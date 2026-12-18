package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsValidPlanningStatus_AllValid(t *testing.T) {
	valid := []PlanningStatus{
		PlanningStatusQueued,
		PlanningStatusAnalyzing,
		PlanningStatusGenerating,
		PlanningStatusAwaitingApproval,
		PlanningStatusApproved,
		PlanningStatusRejected,
		PlanningStatusFailed,
	}

	for _, s := range valid {
		assert.True(t, IsValidPlanningStatus(s), "expected %q to be valid", s)
	}
}

func TestIsValidPlanningStatus_Invalid(t *testing.T) {
	invalid := []PlanningStatus{
		"",
		"unknown",
		"running",
		"QUEUED",
	}

	for _, s := range invalid {
		assert.False(t, IsValidPlanningStatus(s), "expected %q to be invalid", s)
	}
}

func TestIsTerminal_Approved_True(t *testing.T) {
	terminal := []PlanningStatus{
		PlanningStatusApproved,
		PlanningStatusRejected,
		PlanningStatusFailed,
	}

	for _, s := range terminal {
		run := &PlanningRun{Status: s}
		assert.True(t, run.IsTerminal(), "expected %q to be terminal", s)
	}
}

func TestIsTerminal_Queued_False(t *testing.T) {
	nonTerminal := []PlanningStatus{
		PlanningStatusQueued,
		PlanningStatusAnalyzing,
		PlanningStatusGenerating,
		PlanningStatusAwaitingApproval,
	}

	for _, s := range nonTerminal {
		run := &PlanningRun{Status: s}
		assert.False(t, run.IsTerminal(), "expected %q to be non-terminal", s)
	}
}
