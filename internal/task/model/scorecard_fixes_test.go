package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An honest fail or not_run with high confidence claims nothing: no mismatch.
func TestScoreAnswers_FailWithHighConfidenceIsNoMismatch(t *testing.T) {
	sc := []Scenario{{ID: "S1"}, {ID: "S2"}, {ID: "S3"}}
	got := ScoreAnswers(sc, []ScenarioResult{
		{ID: "S1", Result: "fail", EvidenceKind: "reasoning", Confidence: 95, Note: "x"},
		{ID: "S2", Result: "not_run", EvidenceKind: "none", Confidence: 90, Note: "x"},
		{ID: "S3", Result: "pass", EvidenceKind: "reasoning", Confidence: 90},
	})
	require.NotNil(t, got)
	assert.Equal(t, []string{"S3"}, got.Mismatch)
}

// Answers and verdicts of removed scenarios do not make a scorecard (HERO-252).
func TestScoreAnswers_OrphansAreIgnored(t *testing.T) {
	sc := []Scenario{{ID: "S2"}}
	orphanAns := make([]ScenarioResult, 1, 2)
	orphanAns[0] = ScenarioResult{ID: "S1", Result: "pass", EvidenceKind: "test", Evidence: "ok"}
	orphanVerdict := ScenarioVerdict{ID: "S1", Verdict: VerdictAccepted}
	assert.Nil(t, ScoreAnswers(sc, orphanAns))
	assert.Nil(t, ScoreAnswers(sc, nil, orphanVerdict))
	assert.Nil(t, ScoreAnswers(sc, orphanAns, orphanVerdict))
	got := ScoreAnswers(sc, append(orphanAns, ScenarioResult{ID: "S2", Result: "pass", EvidenceKind: "test"}), orphanVerdict)
	require.NotNil(t, got)
	assert.Equal(t, 1, got.Shown)
	assert.Equal(t, 80, got.Score)
}

// An agent may not name prod_check on any scenario (HERO-141).
func TestCheckScenarioResults_AgentCannotForgeProdCheck(t *testing.T) {
	for _, tag := range []string{"manual", "test", "command", "ui", "ci"} {
		sc := []Scenario{{ID: "S1", Tag: tag, Text: "x"}}
		err := CheckScenarioResults([]ScenarioResult{{ID: "S1", Result: "pass", EvidenceKind: "prod_check", Evidence: "HTTP 200 from the page"}}, sc)
		require.Errorf(t, err, "tag %s", tag)
		assert.Contains(t, err.Error(), "prod_check")
	}
}

// A stored @prod check counts only while it still matches the scenario (HERO-252).
func TestProdCheckOf_StaleChecksAreIgnored(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	text := "@prod\nScenario: up\n  Then GET https://x.test/h\n  And expect status 200"
	build := func(mutate func(*Task)) *Task {
		tk := &Task{
			Scenarios:  []Scenario{{ID: "S1", Tag: "prod", Text: text, UpdatedAt: at.Add(-time.Hour)}},
			ProdChecks: []ProdCheck{{ScenarioID: "S1", URL: "https://x.test/h", Pass: true, At: at}},
		}
		if mutate != nil {
			mutate(tk)
		}
		return tk
	}
	assert.NotNil(t, build(nil).ProdCheckOf("S1"), "a fresh check counts")
	assert.Len(t, build(nil).LiveProdChecks(), 1)

	cases := map[string]func(*Task){
		"scenario removed": func(tk *Task) { tk.Scenarios = nil },
		"no longer @prod":  func(tk *Task) { tk.Scenarios[0].Tag = "manual"; tk.Scenarios[0].Text = "Scenario: up\n  Then ok" },
		"url changed": func(tk *Task) {
			tk.Scenarios[0].Text = "@prod\nScenario: up\n  Then GET https://x.test/other\n  And expect status 200"
		},
		"expectation changed": func(tk *Task) { tk.Scenarios[0].UpdatedAt = at.Add(time.Minute) },
		"unparsable now":      func(tk *Task) { tk.Scenarios[0].Text = "@prod\nScenario: up" },
		"another scenario id": func(tk *Task) { tk.ProdChecks[0].ScenarioID = "S9" },
	}
	for name, mutate := range cases {
		tk := build(mutate)
		assert.Nilf(t, tk.ProdCheckOf("S1"), name)
		assert.Emptyf(t, tk.LiveProdChecks(), name)
		assert.Emptyf(t, tk.MachineAnswers(nil), name)
	}
}

// Verdicts archived by a re-report still count, and an omitted confidence
// stays out of the buckets (HERO-143).
func TestComputeCalibration_HistoryAndOmittedConfidence(t *testing.T) {
	v := func(id, verdict string, conf int, set bool) ScenarioVerdict {
		return ScenarioVerdict{ID: id, Verdict: verdict, Claimed: "pass/test", Agent: "bot", Confidence: conf, ConfidenceSet: set}
	}
	tk := &Task{
		VerdictHistory: []ScenarioVerdict{v("S1", VerdictRejected, 90, true), v("S2", VerdictAccepted, 0, false)},
		Verdicts:       []ScenarioVerdict{v("S1", VerdictAccepted, 90, true)},
	}
	cal := ComputeCalibration([]*Task{tk})
	assert.Equal(t, 3, cal.Judged)
	require.Len(t, cal.ByAgent, 1)
	assert.Equal(t, 2, cal.ByAgent[0].Accepted)
	assert.Equal(t, 1, cal.ByAgent[0].Rejected, "the rejected first attempt is not forgotten")
	assert.Equal(t, 2, cal.Buckets[2].Judged(), "80-100")
	assert.Equal(t, 0, cal.Buckets[0].Judged(), "an omitted confidence is not a 0")
	assert.Equal(t, 1, cal.Untracked)
}
