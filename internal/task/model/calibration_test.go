package model_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

func verdicts(n int, verdict, agent, claimed string, conf int) []model.ScenarioVerdict {
	out := make([]model.ScenarioVerdict, n)
	for i := range out {
		out[i] = model.ScenarioVerdict{ID: fmt.Sprintf("S%d", i+1), Verdict: verdict, Agent: agent, Claimed: claimed, Confidence: conf}
	}
	return out
}

func find(t *testing.T, rows []model.CalibrationRow, name string) model.CalibrationRow {
	t.Helper()
	for _, r := range rows {
		if r.Name == name {
			return r
		}
	}
	require.Failf(t, "row missing", "no row %q", name)
	return model.CalibrationRow{}
}

func TestComputeCalibration(t *testing.T) {
	tests := []struct {
		name  string
		tasks []*model.Task
		check func(t *testing.T, c model.Calibration)
	}{
		{"no tasks", nil, func(t *testing.T, c model.Calibration) {
			assert.Zero(t, c.Judged)
			assert.Empty(t, c.ByAgent)
			assert.Len(t, c.Buckets, 3)
		}},
		{"rate hidden under 5 judged, raw counts kept", []*model.Task{
			{Verdicts: append(verdicts(3, "accepted", "a1", "pass/test", 90), verdicts(1, "rejected", "a1", "pass/test", 90)...)},
		}, func(t *testing.T, c model.Calibration) {
			r := find(t, c.ByAgent, "a1")
			assert.Equal(t, 3, r.Accepted)
			assert.Equal(t, 1, r.Rejected)
			assert.Equal(t, "—", r.Rate())
		}},
		{"rate shown from 5 judged", []*model.Task{
			{Verdicts: append(verdicts(4, "accepted", "a1", "pass/ui", 60), verdicts(1, "rejected", "a1", "pass/ui", 60)...)},
		}, func(t *testing.T, c model.Calibration) {
			assert.Equal(t, "80%", find(t, c.ByKind, "ui").Rate())
			assert.Equal(t, 5, find(t, c.Buckets, "50-80").Judged())
		}},
		{"only pass claims count, across tasks", []*model.Task{
			{Verdicts: verdicts(2, "accepted", "a1", "fail/test", 10)},
			{Verdicts: verdicts(1, "rejected", "a1", "partial/ui", 10)},
			{Verdicts: verdicts(1, "", "a1", "pass/ui", 10)},
			{Verdicts: verdicts(1, "accepted", "a2", "pass/test", 80)},
			{Verdicts: verdicts(1, "rejected", "a2", "pass/test", 79)},
		}, func(t *testing.T, c model.Calibration) {
			assert.Equal(t, 2, c.Judged)
			assert.Len(t, c.ByAgent, 1)
			assert.Equal(t, 1, find(t, c.Buckets, "80-100").Accepted)
			assert.Equal(t, 1, find(t, c.Buckets, "50-80").Rejected)
		}},
		{"verdicts without agent: unknown agent, no bucket", []*model.Task{
			{Verdicts: verdicts(2, "accepted", "", "pass/test", 0)},
		}, func(t *testing.T, c model.Calibration) {
			assert.Equal(t, 2, find(t, c.ByAgent, model.UnknownAgent).Accepted)
			assert.Equal(t, 2, c.Untracked)
			assert.Zero(t, find(t, c.Buckets, "0-50").Judged())
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { tt.check(t, model.ComputeCalibration(tt.tasks)) })
	}
}
