package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckScenarioResults(t *testing.T) {
	scs := []Scenario{
		{ID: "S1", Tag: "test", Text: "@test\nScenario: a\nThen ok\ntest: TestLogin"},
		{ID: "S2", Tag: "ui", Text: "@ui\nScenario: b\nThen it shows"},
		{ID: "S3", Tag: "command", Text: "@command\nScenario: c\nThen clean\nexpect: \"0 issues\""},
		{ID: "S4", Tag: "prod", Text: "@prod\nScenario: d\nThen GET https://x.dev/\nexpect status 200"},
		{ID: "S5", Tag: "manual", Text: "Scenario: e\nThen fine"},
	}
	testOut := "=== RUN   TestLogin\n--- PASS: TestLogin (0.01s)\nok  pkg 0.2s"
	for name, tc := range map[string]struct {
		r   ScenarioResult
		err string
	}{
		"test pass":           {r: ScenarioResult{ID: "S1", Result: "pass", EvidenceKind: "test", Evidence: testOut, Confidence: 90}},
		"ui pass with shot":   {r: ScenarioResult{ID: "S2", Result: "pass", EvidenceKind: "ui", Attachments: []string{"a1"}, Confidence: 80}},
		"command pass":        {r: ScenarioResult{ID: "S3", Result: "pass", EvidenceKind: "command", Evidence: "golangci-lint run\n0 issues."}},
		"manual reasoning":    {r: ScenarioResult{ID: "S5", Result: "pass", EvidenceKind: "reasoning", Evidence: "read the handler: the 401 path keeps the URL"}},
		"not run with note":   {r: ScenarioResult{ID: "S5", Result: "not_run", EvidenceKind: "none", Note: "needs the owner's phone"}},
		"unknown id":          {r: ScenarioResult{ID: "S9", Result: "pass", EvidenceKind: "reasoning", Evidence: "x y"}, err: "not one of this task's"},
		"placeholder":         {r: ScenarioResult{ID: "S5", Result: "pass", EvidenceKind: "reasoning", Evidence: "Works!"}, err: "real evidence"},
		"fail without note":   {r: ScenarioResult{ID: "S5", Result: "fail", EvidenceKind: "reasoning", Evidence: "broken here"}, err: "needs a note"},
		"screenshot as test":  {r: ScenarioResult{ID: "S1", Result: "pass", EvidenceKind: "test", Evidence: testOut, Attachments: []string{"a1"}}, err: "paste the test output as text"},
		"ui kind not ui scen": {r: ScenarioResult{ID: "S5", Result: "pass", EvidenceKind: "ui", Attachments: []string{"a1"}}, err: "for @ui scenarios only"},
		"ui pass no shot":     {r: ScenarioResult{ID: "S2", Result: "pass", EvidenceKind: "ui", Evidence: "looked fine to me"}, err: "at least one screenshot"},
		"test name missing":   {r: ScenarioResult{ID: "S1", Result: "pass", EvidenceKind: "test", Evidence: "ok  pkg 0.2s"}, err: "names test TestLogin"},
		"test FAIL line":      {r: ScenarioResult{ID: "S1", Result: "pass", EvidenceKind: "test", Evidence: testOut + "\n--- FAIL: TestOther"}, err: "FAIL line"},
		"expect missing":      {r: ScenarioResult{ID: "S3", Result: "pass", EvidenceKind: "command", Evidence: "3 issues"}, err: `expects "0 issues"`},
		"prod answered":       {r: ScenarioResult{ID: "S4", Result: "pass", EvidenceKind: "prod_check", Evidence: "200 OK"}, err: "iamhero runs its check itself"},
		"bad result":          {r: ScenarioResult{ID: "S5", Result: "maybe", EvidenceKind: "none"}, err: "result must be"},
		"bad confidence":      {r: ScenarioResult{ID: "S5", Result: "partial", EvidenceKind: "reasoning", Evidence: "half of it", Confidence: 120}, err: "0-100"},
		"http link":           {r: ScenarioResult{ID: "S5", Result: "pass", EvidenceKind: "reasoning", Evidence: "see the log", Link: "http://x.dev"}, err: "https"},
	} {
		t.Run(name, func(t *testing.T) {
			err := CheckScenarioResults([]ScenarioResult{tc.r}, scs)
			if tc.err == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.err)
		})
	}
	dup := ScenarioResult{ID: "S5", Result: "not_run", EvidenceKind: "none", Note: "later"}
	require.ErrorContains(t, CheckScenarioResults([]ScenarioResult{dup, dup}, scs), "answered twice")
}
