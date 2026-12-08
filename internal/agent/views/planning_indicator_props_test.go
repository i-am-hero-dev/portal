package views

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// planningStatusColor
// ---------------------------------------------------------------------------

func TestPlanningStatusColor_Queued_ReturnsGray(t *testing.T) {
	got := planningStatusColor("queued")
	assert.Contains(t, got, "t-c-gray")
	assert.Contains(t, got, "animate-pulse")
}

func TestPlanningStatusColor_Analyzing_ReturnsBlue(t *testing.T) {
	got := planningStatusColor("analyzing")
	assert.Contains(t, got, "t-c-blue")
	assert.Contains(t, got, "animate-pulse")
}

func TestPlanningStatusColor_Generating_ReturnsTeal(t *testing.T) {
	got := planningStatusColor("generating")
	assert.Contains(t, got, "t-c-teal")
	assert.Contains(t, got, "animate-pulse")
}

func TestPlanningStatusColor_AwaitingApproval_ReturnsAmber(t *testing.T) {
	got := planningStatusColor("awaiting_approval")
	assert.Contains(t, got, "t-s-amber")
	assert.NotContains(t, got, "animate-pulse")
}

func TestPlanningStatusColor_Approved_ReturnsGreen(t *testing.T) {
	got := planningStatusColor("approved")
	assert.Contains(t, got, "t-s-green")
	assert.NotContains(t, got, "animate-pulse")
}

func TestPlanningStatusColor_Failed_ReturnsRed(t *testing.T) {
	got := planningStatusColor("failed")
	assert.Contains(t, got, "t-s-red")
}

func TestPlanningStatusColor_Rejected_ReturnsRed(t *testing.T) {
	got := planningStatusColor("rejected")
	assert.Contains(t, got, "t-s-red")
}

func TestPlanningStatusColor_Unknown_ReturnsDefault(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{name: "empty string", input: ""},
		{name: "unknown value", input: "processing"},
		{name: "uppercase Queued", input: "Queued"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := planningStatusColor(tt.input)
			assert.Contains(t, got, "t-c-gray")
		})
	}
}

// ---------------------------------------------------------------------------
// isTerminalStatus
// ---------------------------------------------------------------------------

func TestIsTerminalStatus_Approved_True(t *testing.T) {
	require.True(t, isTerminalStatus("approved"))
}

func TestIsTerminalStatus_Rejected_True(t *testing.T) {
	require.True(t, isTerminalStatus("rejected"))
}

func TestIsTerminalStatus_Failed_True(t *testing.T) {
	require.True(t, isTerminalStatus("failed"))
}

func TestIsTerminalStatus_Queued_False(t *testing.T) {
	require.False(t, isTerminalStatus("queued"))
}

func TestIsTerminalStatus_Analyzing_False(t *testing.T) {
	require.False(t, isTerminalStatus("analyzing"))
}

// ---------------------------------------------------------------------------
// stepLabel
// ---------------------------------------------------------------------------

func TestStepLabel_AllSteps(t *testing.T) {
	tests := []struct {
		status string
		want   string
	}{
		{"queued", "Queued"},
		{"analyzing", "Gathering context (step 1/3)"},
		{"generating", "Generating plan (step 2/3)"},
		{"awaiting_approval", "Ready for review"},
		{"approved", "Approved"},
		{"rejected", "Rejected"},
		{"failed", "Failed"},
	}

	for _, tt := range tests {
		t.Run(tt.status, func(t *testing.T) {
			assert.Equal(t, tt.want, stepLabel(tt.status))
		})
	}
}

func TestStepLabel_Unknown_ReturnsInput(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{name: "empty string", input: ""},
		{name: "custom value", input: "custom_step"},
		{name: "uppercase", input: "QUEUED"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := stepLabel(tt.input)
			assert.Equal(t, tt.input, got, "unknown status should be returned as-is")
		})
	}
}
