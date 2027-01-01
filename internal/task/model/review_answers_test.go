package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckReviewAnswers(t *testing.T) {
	scenarios := []Scenario{{ID: "S1", Tag: "manual"}, {ID: "S11", Tag: "prod"}, {ID: "S2", Tag: "test"}}
	answer := func(id, evidence string) ScenarioResult {
		return ScenarioResult{ID: id, Result: "pass", EvidenceKind: "reasoning", Evidence: evidence}
	}
	read := "git log shows 41 commits, as the table says"
	for name, c := range map[string]struct {
		in   []ScenarioResult
		want string
	}{
		"manual":           {in: []ScenarioResult{answer("S1", read)}},
		"none":             {},
		"production":       {in: []ScenarioResult{answer("S11", read)}, want: "S11 is a @prod scenario"},
		"a test":           {in: []ScenarioResult{answer("S2", read)}, want: "S2 is a @test scenario"},
		"unknown":          {in: []ScenarioResult{answer("S3", read)}, want: "not one of this task's scenarios"},
		"no id":            {in: []ScenarioResult{answer("", read)}, want: "not one of this task's scenarios"},
		"other case":       {in: []ScenarioResult{answer("s1", read)}, want: "not one of this task's scenarios"},
		"twice":            {in: []ScenarioResult{answer("S1", read), answer("S1", read)}, want: "answered twice"},
		"no evidence":      {in: []ScenarioResult{answer("S1", " ")}, want: "what you read and where"},
		"nothing in it":    {in: []ScenarioResult{answer("S1", "Verified.")}, want: "what you read and where"},
		"at the limit":     {in: []ScenarioResult{answer("S1", strings.Repeat("ї", maxEvidenceLen))}},
		"one over it":      {in: []ScenarioResult{answer("S1", strings.Repeat("ї", maxEvidenceLen+1))}, want: "max 2000"},
		"a fail with none": {in: []ScenarioResult{{ID: "S1", Result: "fail", EvidenceKind: "reasoning", Note: "x"}}, want: "what you read and where"},
	} {
		t.Run(name, func(t *testing.T) {
			err := CheckReviewAnswers(c.in, scenarios)
			if c.want == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, c.want)
		})
	}
}
