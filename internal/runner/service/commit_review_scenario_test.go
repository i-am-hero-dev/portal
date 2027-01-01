package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
)

// The next review checks the test of each point first. The scenario may change before that
// review runs, so it gets the text, and an id only when the scenario is still that text.
func TestEarlierBack_NamesTheScenarioOfAPoint(t *testing.T) {
	text := func(name string) string { return "@test\nScenario: " + name + "\nGiven a push\n  Then it is read" }
	line := func(name string) string { return "@test Scenario: " + name + " Given a push Then it is read" }
	points := []taskmodel.ReviewPoint{
		{Severity: "blocker", What: "added", Scenario: text("a late push")},
		{Severity: "should", What: "cited", ScenarioID: "S1", Scenario: text("the first")},
		{Severity: "should", What: "cited, replaced since", ScenarioID: "S3", Scenario: text("the third")},
		{Severity: "should", What: "cited, removed since", ScenarioID: "S9", Scenario: text("gone")},
		{Severity: "should", What: "cited, added again since", ScenarioID: "S8", Scenario: text("back again")},
		{Severity: "nit", What: "none"},
	}
	back := func(by, sha string) *taskmodel.Comment {
		return &taskmodel.Comment{AuthorID: by, Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: sha, Points: points}}
	}
	task := &taskmodel.Task{Scenarios: []taskmodel.Scenario{
		{ID: "S1", Text: text("the first")}, {ID: "S2", Text: text("a late push")}, {ID: "S3", Text: text("something else")}, {ID: "S10", Text: text("back again")},
	}}
	e := earlierBack(task, []*taskmodel.Comment{back("t#codex-1", "aaaaaaa1"), back("t#other", "ccccccc1")}, "bbbbbbb1")
	require.NotNil(t, e)
	want := []string{
		"[blocker] added (its test, scenario S2: " + line("a late push") + ")",
		"[should] cited (its test, scenario S1: " + line("the first") + ")",
		"[should] cited, replaced since (its test, not on the task as it was written: " + line("the third") + ")",
		"[should] cited, removed since (its test, not on the task as it was written: " + line("gone") + ")",
		"[should] cited, added again since (its test, scenario S10: " + line("back again") + ")",
		"[nit] none",
	}
	assert.Equal(t, want, e.Points[:len(points)])
	assert.Equal(t, want[0]+" (of a later review, at commit ccccccc1)", e.Points[len(points)])
}
