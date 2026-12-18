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
