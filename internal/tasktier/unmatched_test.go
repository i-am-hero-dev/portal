package tasktier_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/tasktier"
)

func unmatchedSet() tasktier.Set {
	set := tasktier.Builtin()
	for i := range set {
		if set[i].Name == "contract" {
			set[i].Unmatched = "fix"
		}
	}
	return set
}

func TestResolve_Unmatched(t *testing.T) {
	set := unmatchedSet()
	read := func(state, version string) tasktier.Actual { return tasktier.Actual{State: state, Version: version} }
	full := read(tasktier.StateComplete, set.Version())
	for name, tc := range map[string]struct {
		v     tasktier.Values
		from  string
		tier  string
		known bool
	}{
		"a full read with no hit": {tasktier.Values{Predicted: "contract", Actual: full}, tasktier.FromUnmatched, "fix", true},
		"a guess of another tier": {tasktier.Values{Predicted: "addition", Actual: full}, tasktier.FromPredicted, "addition", true},
		"not read yet":            {tasktier.Values{Predicted: "contract"}, tasktier.FromPredicted, "contract", false},
		"not readable":            {tasktier.Values{Predicted: "contract", Actual: read(tasktier.StateUnavailable, set.Version())}, tasktier.FromPredicted, "contract", false},
		"no code":                 {tasktier.Values{Predicted: "contract", Actual: read(tasktier.StateNotApplicable, set.Version())}, tasktier.FromPredicted, "contract", true},
		"read under an older set": {tasktier.Values{Predicted: "contract", Actual: read(tasktier.StateComplete, tasktier.Builtin().Version())}, tasktier.FromPredicted, "contract", true},
		"the owner's own value":   {tasktier.Values{Predicted: "contract", Owner: "contract", Actual: full}, tasktier.FromOwner, "contract", true},
	} {
		e := tasktier.Resolve(&tc.v, set, true)
		assert.Equal(t, tc.from, e.From, name)
		assert.Equal(t, []string{tc.tier}, e.Names, name)
		assert.Equal(t, tc.known, e.Known, name)
	}
}

func TestParse_Unmatched(t *testing.T) {
	const good = "tiers:\n  - name: fix\n  - name: contract\n    paths: [\"db/**\"]\n    unmatched: fix\n"
	set, issues := tasktier.ParseYAML([]byte(good))
	assert.Empty(t, issues)
	again, issues := tasktier.ParseYAML(tasktier.MarshalYAML(set))
	assert.Empty(t, issues)
	assert.Equal(t, set, again)
	for name, tc := range map[string]struct{ from, to, says string }{
		"no paths in the tier":  {"    paths: [\"db/**\"]\n", "", "needs paths"},
		"not a tier of the set": {"unmatched: fix", "unmatched: fixes", "is not a tier"},
		"itself":                {"unmatched: fix", "unmatched: contract", "must be a tier without"},
		"a tier that is split":  {"name: fix\n", "name: fix\n    split: true\n", "must be a tier without"},
		"a tier that has paths": {"name: fix\n", "name: fix\n    paths: [\"a/**\"]\n", "must be a tier without"},
	} {
		_, issues := tasktier.ParseYAML([]byte(strings.Replace(good, tc.from, tc.to, 1)))
		if assert.Len(t, issues, 1, name) {
			assert.Contains(t, issues[0].Message, tc.says, name)
			assert.Equal(t, "unmatched", issues[0].Key, name)
		}
	}
}
