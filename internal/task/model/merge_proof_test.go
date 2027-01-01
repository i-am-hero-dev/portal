package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestProofBeforeMerge(t *testing.T) {
	accepted, rejected := []ScenarioVerdict{{ID: "S1", Verdict: VerdictAccepted}}, []ScenarioVerdict{{ID: "S1", Verdict: VerdictRejected}}
	pass := []ScenarioResult{{ID: "S1", Result: "pass"}}
	for name, c := range map[string]struct {
		sc       Scenario
		answers  []ScenarioResult
		verdicts []ScenarioVerdict
		want     MergeProof
	}{
		"a pass":                            {Scenario{Tag: "test"}, pass, nil, MergeProof{Proven: 1}},
		"no answer":                         {Scenario{Tag: "ui"}, nil, nil, MergeProof{Open: []string{"S1 has no answer"}}},
		"the answer of another one":         {Scenario{Tag: "ui"}, []ScenarioResult{{ID: "S12", Result: "pass"}}, nil, MergeProof{Open: []string{"S1 has no answer"}}},
		"fail":                              {Scenario{Tag: "command"}, []ScenarioResult{{ID: "S1", Result: "fail"}}, nil, MergeProof{Open: []string{"S1 failed"}}},
		"partial":                           {Scenario{Tag: "test"}, []ScenarioResult{{ID: "S1", Result: "partial"}}, nil, MergeProof{Open: []string{"S1 passed only in part"}}},
		"not run":                           {Scenario{Tag: "test"}, []ScenarioResult{{ID: "S1", Result: "not_run"}}, nil, MergeProof{Open: []string{"S1 was not run"}}},
		"accepted without an answer":        {Scenario{Tag: "test"}, nil, accepted, MergeProof{Proven: 1}},
		"rejected with a pass":              {Scenario{Tag: "test"}, pass, rejected, MergeProof{Open: []string{"S1 was rejected"}}},
		"on production":                     {Scenario{Tag: "prod"}, nil, nil, MergeProof{Later: []string{"S1"}}},
		"by hand":                           {Scenario{Tag: "manual"}, nil, nil, MergeProof{Later: []string{"S1"}}},
		"no tag":                            {Scenario{}, nil, nil, MergeProof{Later: []string{"S1"}}},
		"added by the session":              {Scenario{Tag: "test", AddedDuringWork: true}, nil, nil, MergeProof{}},
		"added by the session and rejected": {Scenario{Tag: "test", AddedDuringWork: true}, pass, rejected, MergeProof{Open: []string{"S1 was rejected"}}},
		"a check without a name":            {Scenario{Tag: "ci", Text: "@ci"}, pass, nil, MergeProof{Open: []string{"S1 names no check"}}},
		"added by the session and accepted": {Scenario{Tag: "test", AddedDuringWork: true}, nil, accepted, MergeProof{Proven: 1}},
	} {
		c.sc.ID = "S1"
		task := &Task{Scenarios: []Scenario{c.sc}, LastAnswers: c.answers, Verdicts: c.verdicts}
		assert.Equal(t, c.want, task.ProofBeforeMerge(&HeadChecks{}), name)
	}
}
