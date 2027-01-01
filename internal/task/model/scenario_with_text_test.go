package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestScenarioWithText(t *testing.T) {
	tk := &Task{
		Scenarios: []Scenario{{ID: "S1", Text: "one"}, {ID: "S2", Text: "two, edited"}},
		ScenarioHistory: []ScenarioChange{
			{ID: "S2", Action: ScenarioAdded, After: "two"}, {ID: "S2", Action: ScenarioEdited, Before: "two", After: "two, edited"},
			{ID: "S3", Action: ScenarioAdded, After: "three"}, {ID: "S3", Action: ScenarioRemoved, Before: "three"},
		},
	}
	for text, want := range map[string]string{"one": "S1", "two": "", "two, edited": "S2", "three": "", "never": ""} {
		require.Equal(t, want, tk.ScenarioWithText(text), text)
	}
}
