package service

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/tasktier"
)

func TestRunNote(t *testing.T) {
	set := tasktier.Set{
		{Name: "fix", Automerge: true},
		{Name: "contract", Paths: []string{"db/migrations/**", "api/**"}, PersonCheck: true},
		{Name: "security", Paths: []string{".github/**"}},
		{Name: "docs", Paths: []string{"docs/**"}, Automerge: true},
	}
	known := tasktier.Effective{Known: true, Names: []string{"fix"}}
	tests := []struct {
		name      string
		eff       tasktier.Effective
		gates     bool
		predicted string
		want      []string
		not       []string
	}{
		{"known tier lists the others, no promise with gates off", known, false, "",
			[]string{"Task tier: fix.", "contract: db/migrations/**, api/**", "security: .github/**", "say so in report_progress"}, []string{"held", "closes"}},
		{"gates on tags each tier by its own flags", known, true, "",
			[]string{"contract (a PR is held at merge, a person closes the task)", "security (a PR is held at merge)", "docs: docs/**"}, []string{"docs (a PR"}},
		{"own tier is not listed as other", tasktier.Effective{Known: true, Names: []string{"contract"}}, false, "",
			[]string{"Task tier: contract.", "security: .github/**"}, []string{"db/migrations"}},
		{"unknown tier", tasktier.Effective{}, false, "", []string{"not decided yet", "contract:"}, nil},
		{"a prediction that is not confirmed is named as such", tasktier.Effective{}, false, "fix",
			[]string{"predicted fix, not confirmed yet"}, []string{"not decided yet"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := runNote(&tc.eff, set, tc.gates, tc.predicted)
			for _, w := range tc.want {
				assert.Contains(t, got, w)
			}
			for _, n := range tc.not {
				assert.NotContains(t, got, n)
			}
			assert.NotContains(t, got, "\n", "one line")
		})
	}
}

func TestRunNote_NoPathRulesIsJustTheTier(t *testing.T) {
	got := runNote(&tasktier.Effective{Known: true, Names: []string{"fix"}}, tasktier.Set{{Name: "fix"}}, true, "")
	assert.Equal(t, "Task tier: fix.", got)
}

func TestRunNote_TheTestsOfTheTier(t *testing.T) {
	cmd, none := "npm test -- --changed", ""
	set := tasktier.Set{{Name: "fix", Tests: &cmd}, {Name: "docs", Tests: &none}, {Name: "old"}}
	note := func(name string) string {
		eff := tasktier.Resolve(&tasktier.Values{Predicted: name}, set, true)
		return runNote(&eff, set, false, name)
	}
	assert.Contains(t, note("fix"), "run `npm test -- --changed` and name it")
	assert.Contains(t, note("fix"), "The full suite is the project's CI")
	assert.Contains(t, note("docs"), "needs no tests before the hand-over")
	assert.Contains(t, note("old"), "the project's own rules", "the tier says nothing, the set does")
	for _, name := range []string{"fix", "docs", "old", ""} {
		assert.Contains(t, note(name), "if it fits another tier too, also run the tests of that one", "the tier is a guess: "+name)
	}

	mixed := tasktier.Resolve(&tasktier.Values{Actual: tasktier.Actual{State: tasktier.StateComplete, Names: []string{"fix", "old"}}}, set, true)
	assert.Contains(t, runNote(&mixed, set, false, ""), "run `npm test -- --changed` and name it with the result in the \"verified\" of report_progress. Run the tests that the project's own rules ask for as well.")

	silent := tasktier.Set{{Name: "fix"}, {Name: "docs"}}
	eff := tasktier.Resolve(&tasktier.Values{Predicted: "fix"}, silent, true)
	got := runNote(&eff, silent, false, "fix")
	assert.NotContains(t, got, "tests")
	assert.NotContains(t, got, "suite")
}
