package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The same answers always give the same score; confidence never moves it.
func TestScoreAnswers(t *testing.T) {
	scs := []Scenario{{ID: "S1"}, {ID: "S2"}, {ID: "S3"}, {ID: "S4"}}
	answers := []ScenarioResult{
		{ID: "S1", Result: "pass", EvidenceKind: "test", Confidence: 10},
		{ID: "S2", Result: "partial", EvidenceKind: "command", Confidence: 50},
		{ID: "S3", Result: "pass", EvidenceKind: "reasoning", Confidence: 95},
		{ID: "S9", Result: "pass", EvidenceKind: "prod_check"}, // not a scenario any more
	}
	got := ScoreAnswers(scs, answers)
	// (0.8×1 + 0.8×0.5 + 0.2×1 + 0) / 4 = 0.35
	require.Equal(t, &Scorecard{Total: 4, Shown: 2, Claimed: 1, Score: 35, Mismatch: []string{"S3"}}, got)

	answers[0].Confidence, answers[2].Confidence = 100, 0
	again := ScoreAnswers(scs, answers)
	require.Equal(t, 35, again.Score, "confidence does not change the score")
	require.Empty(t, again.Mismatch)

	require.Nil(t, ScoreAnswers(nil, answers), "no scenarios: nothing")
	require.Nil(t, ScoreAnswers(scs, nil), "no answers: nothing")
	require.Equal(t, 100, ScoreAnswers([]Scenario{{ID: "S1"}}, []ScenarioResult{{ID: "S1", Result: "pass", EvidenceKind: "prod_check"}}).Score)
}

// Every evidence kind and result has a weight (the table is complete).
func TestScoreTablesCoverEveryValue(t *testing.T) {
	for _, k := range EvidenceKinds {
		_, ok := EvidenceWeights[k]
		require.True(t, ok, k)
	}
	for _, r := range ScenarioResults {
		_, ok := ResultFactors[r]
		require.True(t, ok, r)
	}
}

// The owner's verdict wins: accepted counts as shown at full weight,
// rejected scores nothing (HERO-142).
func TestScoreAnswers_Verdicts(t *testing.T) {
	scs := []Scenario{{ID: "S1"}, {ID: "S2"}, {ID: "S3"}}
	answers := []ScenarioResult{
		{ID: "S1", Result: "pass", EvidenceKind: "ui"},
		{ID: "S2", Result: "pass", EvidenceKind: "test"},
	}
	got := ScoreAnswers(scs, answers, ScenarioVerdict{ID: "S1", Verdict: VerdictAccepted}, ScenarioVerdict{ID: "S2", Verdict: VerdictRejected})
	require.Equal(t, 1, got.Shown)
	require.Equal(t, 0, got.Claimed)
	require.Equal(t, 1, got.Rejected)
	require.Equal(t, 33, got.Score, "1 / 3")
	only := ScoreAnswers(scs, nil, ScenarioVerdict{ID: "S3", Verdict: VerdictAccepted})
	require.Equal(t, 1, only.Shown, "the owner may accept a scenario nobody answered")
}
