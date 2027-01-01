package tasktier

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSet_Strictest(t *testing.T) {
	set := Set{
		{Name: "docs", Automerge: true},
		{Name: "fix", Automerge: true},
		{Name: "addition"},
		{Name: "contract", PersonCheck: true},
		{Name: "big", Split: true},
		{Name: "person-auto", PersonCheck: true, Automerge: true},
	}
	tests := []struct {
		name  string
		names []string
		want  string
		ok    bool
	}{
		{"split and person check: no tier has both", []string{"big", "contract"}, "", false},
		{"person check with automerge and a no-automerge part: no tier has both", []string{"person-auto", "addition"}, "", false},
		{"no automerge beats automerge", []string{"docs", "addition"}, "addition", true},
		{"person check beats no automerge", []string{"addition", "contract", "docs"}, "contract", true},
		{"person check with automerge covers an automerge part", []string{"fix", "person-auto"}, "person-auto", true},
		{"tie goes to the first in the set", []string{"fix", "docs"}, "docs", true},
		{"order of names does not matter", []string{"contract", "addition"}, "contract", true},
		{"split covers a no-automerge part", []string{"addition", "big"}, "big", true},
		{"a name the set no longer has: no answer", []string{"nope", "fix"}, "", false},
		{"nothing known", []string{"nope"}, "", false},
		{"no names", nil, "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := set.Strictest(tc.names)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.ok, ok)
		})
	}
}

// Whatever the parts, a returned tier never holds back less than any part
// does, checked over every pair and triple of the built-in tiers.
func TestSet_Strictest_NeverWeakerThanAnyPart(t *testing.T) {
	set := Builtin()
	names := set.Names()
	for i := range names {
		for j := i; j < len(names); j++ {
			for k := j; k < len(names); k++ {
				parts := []string{names[i], names[j], names[k]}
				got, ok := set.Strictest(parts)
				if !ok {
					continue
				}
				best, _ := set.Find(got)
				for _, p := range parts {
					part, _ := set.Find(p)
					assert.True(t, gatesOf(best).covers(gatesOf(part)), "%s must cover %s", got, p)
				}
			}
		}
	}
}

// The built-in multi (must be split) and contract (a person closes) have no
// tier that is both, so a task mixing them gets none rather than a weaker one.
func TestSet_Strictest_MultiAndContractHaveNoSingleAnswer(t *testing.T) {
	name, ok := Builtin().Strictest([]string{"multi", "contract"})
	assert.False(t, ok, "got %q", name)
}
