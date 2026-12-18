package web

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
)

// A row shows the scorecard chip only for a task with scenarios and answers.
func TestTaskRow_ScoreChipOnlyWithScenarios(t *testing.T) {
	sc := taskmodel.ScoreAnswers(
		[]taskmodel.Scenario{{ID: "S1"}, {ID: "S2"}},
		[]taskmodel.ScenarioResult{{ID: "S1", Result: "pass", EvidenceKind: "test"}},
	)
	var with, without bytes.Buffer
	require.NoError(t, TaskRowItem(TaskRow{ID: "a", Key: "HERO-1", Title: "t", Score: sc}).Render(context.Background(), &with))
	require.NoError(t, TaskRowItem(TaskRow{ID: "b", Key: "HERO-2", Title: "t"}).Render(context.Background(), &without))
	require.Contains(t, with.String(), "1/2 shown")
	require.NotContains(t, without.String(), "shown")
}
