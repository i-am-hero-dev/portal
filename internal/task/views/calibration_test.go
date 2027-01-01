package views

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

func renderCalibration(t *testing.T, c model.Calibration) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, CalibrationPage(CalibrationData{Cal: c}).Render(context.Background(), &buf))
	return buf.String()
}

// Agent names are written by agents: no live markup comes out.
func TestCalibrationPage_EscapesAgentName(t *testing.T) {
	c := model.ComputeCalibration([]*model.Task{{Verdicts: []model.ScenarioVerdict{
		{ID: "S1", Verdict: "accepted", Claimed: "pass/test", Agent: payload, Confidence: 90},
	}}})
	html := renderCalibration(t, c)
	assert.NotContains(t, html, "<img src=x")
	assert.NotContains(t, html, "<script>alert")
	assert.Contains(t, html, "&lt;img src=x")
}

func TestCalibrationPage_EmptyIsOneLine(t *testing.T) {
	html := renderCalibration(t, model.ComputeCalibration(nil))
	assert.Contains(t, html, "no verdicts on pass claims yet")
	assert.NotContains(t, html, "<table")
}

func TestCalibrationPage_RateDashUnderFiveWithCounts(t *testing.T) {
	c := model.ComputeCalibration([]*model.Task{{Verdicts: []model.ScenarioVerdict{
		{ID: "S1", Verdict: "accepted", Claimed: "pass/ui", Agent: "bot", Confidence: 90},
		{ID: "S2", Verdict: "rejected", Claimed: "pass/ui", Agent: "bot", Confidence: 90},
	}}})
	html := renderCalibration(t, c)
	assert.Contains(t, html, ">—<")
	assert.Contains(t, html, "bot")
}
