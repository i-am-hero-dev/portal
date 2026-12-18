package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const ciText = "@ci\nScenario: unit tests pass\n  Then the check is green\n  And check: build / test"

func ciTask() *Task {
	return &Task{Scenarios: []Scenario{
		{ID: "S1", Tag: "ci", Text: ciText},
		{ID: "S2", Tag: "manual", Text: "Scenario: x\nThen y"},
		{ID: "S3", Tag: "ci", Text: "@ci\nScenario: lint\nThen green\ncheck: lint"},
	}}
}

func TestParseCIName(t *testing.T) {
	name, ok := ParseCIName(ciText)
	require.True(t, ok)
	require.Equal(t, "build / test", name, "a Gherkin keyword may precede the check line")
	_, ok = ParseCIName("Scenario: x\nThen y")
	require.False(t, ok, "not a @ci scenario")
	_, ok = ParseCIName("@ci\nScenario: x\nThen y")
	require.False(t, ok, "a @ci scenario without check: is refused by ParseScenario")
}

func TestCIConclusion(t *testing.T) {
	for conclusion, want := range map[string][2]bool{
		"success": {true, true}, "failure": {false, true}, "cancelled": {false, false}, "timed_out": {false, true},
		"action_required": {false, true}, "neutral": {false, false}, "skipped": {false, false},
	} {
		pass, store := CIConclusion(conclusion)
		assert.Equal(t, want, [2]bool{pass, store}, conclusion)
	}
}

func TestCheckRunUpdates_MatchesNameExactlyAndIsIdempotent(t *testing.T) {
	tk := ciTask()
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	run := CIRun{Name: "build / test", Conclusion: "success", URL: "https://github.com/o/r/runs/1", SHA: "a", At: at}

	got := tk.CheckRunUpdates(run)
	require.Equal(t, []CICheck{{ScenarioID: "S1", Name: "build / test", Pass: true, Conclusion: "success", URL: run.URL, SHA: "a", At: at}}, got)

	run.Name = "Build / Test"
	require.Empty(t, tk.CheckRunUpdates(run), "the name is case-sensitive")

	tk.CIChecks = got
	run.Name = "build / test"
	require.Empty(t, tk.CheckRunUpdates(run), "a re-delivery changes nothing")
	run.At = at.Add(-time.Hour)
	run.Conclusion = "failure"
	require.Empty(t, tk.CheckRunUpdates(run), "an older run never replaces a newer one")
	run.At = at.Add(time.Hour)
	got = tk.CheckRunUpdates(run)
	require.Len(t, got, 1)
	require.False(t, got[0].Pass, "a later run replaces it")
}

func TestCheckRunUpdates_NeutralAndOtherHostsAreHandled(t *testing.T) {
	tk := ciTask()
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	require.Empty(t, tk.CheckRunUpdates(CIRun{Name: "lint", Conclusion: "skipped", At: at}))
	require.Empty(t, tk.CheckRunUpdates(CIRun{Name: "lint", Conclusion: "neutral", At: at}))
	got := tk.CheckRunUpdates(CIRun{Name: "lint", Conclusion: "failure", URL: "https://evil.example/x", At: at})
	require.Len(t, got, 1)
	require.Equal(t, "S3", got[0].ScenarioID)
	require.Empty(t, got[0].URL, "only github.com links are kept")
}

func TestMachineAnswers_CIReplacesTheAgentsAnswerAndScoresAsShown(t *testing.T) {
	tk := ciTask()
	tk.LastAnswers = []ScenarioResult{{ID: "S1", Result: "pass", EvidenceKind: "reasoning", Confidence: 95}}
	tk.CIChecks = []CICheck{
		{ScenarioID: "S1", Name: "build / test", Pass: true},
		{ScenarioID: "S3", Name: "an older name", Pass: true}, // the scenario now says "lint"
	}
	got := tk.MachineAnswers(tk.LastAnswers)
	require.Equal(t, []ScenarioResult{{ID: "S1", Result: "pass", EvidenceKind: "ci", Confidence: 100, Evidence: "GitHub check run build / test"}}, got)
	sc := ScoreAnswers(tk.Scenarios, got)
	require.Equal(t, 1, sc.Shown)
	require.Empty(t, sc.Mismatch)
}

func TestCheckScenarioResults_AgentCannotSendCIEvidence(t *testing.T) {
	err := CheckScenarioResults([]ScenarioResult{{ID: "S1", Result: "pass", EvidenceKind: "ci", Evidence: "green on github"}}, ciTask().Scenarios)
	require.ErrorContains(t, err, "written by GitHub check runs")
}

func TestCheckRunUpdates_OlderCommitSlowRunDoesNotOverwrite(t *testing.T) {
	tk := ciTask()
	newer := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	tk.CIChecks = []CICheck{{ScenarioID: "S1", Name: "build / test", Pass: true, SHA: "b", At: newer, CommitUnix: newer.Unix()}}
	// the old commit's run finished later (At is later) but its commit is older
	slow := CIRun{Name: "build / test", Conclusion: "failure", SHA: "a", At: newer.Add(time.Hour), CommitUnix: newer.Add(-time.Hour).Unix()}
	require.Empty(t, tk.CheckRunUpdates(slow))
	// a newer commit replaces even if it completed earlier than the stored run
	fast := CIRun{Name: "build / test", Conclusion: "failure", SHA: "c", At: newer.Add(-time.Minute), CommitUnix: newer.Add(time.Minute).Unix()}
	require.Len(t, tk.CheckRunUpdates(fast), 1)
}

func TestUnreportedScenarios_SkipsCIScenarioWithCheck(t *testing.T) {
	tk := ciTask()
	require.Equal(t, []string{"S1", "S2", "S3"}, tk.UnreportedScenarios())
	tk.CIChecks = []CICheck{{ScenarioID: "S1", Name: "build / test", Pass: true}}
	require.Equal(t, []string{"S2", "S3"}, tk.UnreportedScenarios(), "GitHub answered S1")
	tk.CIChecks[0].Name = "old name"
	require.Contains(t, tk.UnreportedScenarios(), "S1", "a check of an edited check: name does not count")
}
