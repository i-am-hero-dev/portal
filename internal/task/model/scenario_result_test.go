package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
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
		"test FAIL line":      {r: ScenarioResult{ID: "S1", Result: "pass", EvidenceKind: "test", Evidence: testOut + "\n--- FAIL: TestOther"}, err: "failure line"},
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

// The FAIL check reads go test failure lines only; a sentence that says there
// were none is not a failure.
func TestFailLineRe_NegatedMentionsAreNotFailures(t *testing.T) {
	cases := map[string]bool{
		"--- FAIL: TestX (0.00s)":                  true,
		"  --- FAIL: TestX/sub (0.00s)":            true,
		"FAIL\tiamhero.dev/internal/x\t0.3s":       true,
		"ok  \tx\t0.1s\nFAIL":                      true,
		"ok  \tx\t0.1s\nFAIL  ":                    true,
		"the full suite ran with no FAIL lines":    false,
		"0 FAIL":                                   false,
		"without FAIL lines, all ok":               false,
		"no --- FAIL: line anywhere":               false,
		"grep FAIL found nothing":                  false,
		"ok  \tx\t0.1s\nno FAIL, no panic":         false,
		"PASS":                                     false,
		"ok  \tx\t0.1s\r\nFAIL\r\n":                true,
		"ok x\rFAIL\rok y":                         true,
		"--- FAIL: TestX (0.00s)\r\n":              true,
		"panic: runtime error: index out of range": true,
		"ok x\r\n  panic: boom\r\n":                true,
		"the run did not panic: all ok":            false,
		"no panic: anywhere in the output":         false,
		"TestFAILover passed":                      false,
	}
	for in, want := range cases {
		assert.Equal(t, want, hasFailLine(in), in)
	}
}
