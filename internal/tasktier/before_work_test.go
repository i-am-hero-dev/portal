package tasktier

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTierBeforeWork(t *testing.T) {
	set := Set{{Name: "fix", NoArchitect: true}, {Name: "infra"}}
	for name, c := range map[string]struct {
		v      *Values
		want   BeforeWork
		passed string
	}{
		"nothing stored":           {nil, BeforeWork{From: FromNone}, ""},
		"no tier":                  {&Values{}, BeforeWork{From: FromNone}, ""},
		"predicted, skips":         {&Values{Predicted: "fix"}, BeforeWork{"fix", FromPredicted, true}, "passed by tier fix (predicted)"},
		"predicted, needs it":      {&Values{Predicted: "infra"}, BeforeWork{"infra", FromPredicted, false}, ""},
		"a reader's correction":    {&Values{Predicted: "fix", PredictedByReader: true}, BeforeWork{"fix", FromPredicted, false}, ""},
		"the owner over a reader":  {&Values{Owner: "fix", Predicted: "fix", PredictedByReader: true}, BeforeWork{"fix", FromOwner, true}, "passed by tier fix (set by the owner)"},
		"predicted, left the set":  {&Values{Predicted: "gone"}, BeforeWork{From: FromNone}, ""},
		"the owner says skip":      {&Values{Owner: "fix", Predicted: "infra"}, BeforeWork{"fix", FromOwner, true}, "passed by tier fix (set by the owner)"},
		"the owner says needs it":  {&Values{Owner: "infra", Predicted: "fix"}, BeforeWork{"infra", FromOwner, false}, ""},
		"the owner's left the set": {&Values{Owner: "gone", Predicted: "fix"}, BeforeWork{From: FromNone}, ""},
		"the diff does not matter": {&Values{Predicted: "fix", Actual: Actual{State: StateComplete, Names: []string{"infra"}}}, BeforeWork{"fix", FromPredicted, true}, "passed by tier fix (predicted)"},
		"a diff that was not read": {&Values{Predicted: "fix", Actual: Actual{State: StatePending}}, BeforeWork{"fix", FromPredicted, true}, "passed by tier fix (predicted)"},
	} {
		t.Run(name, func(t *testing.T) {
			got := TierBeforeWork(c.v, set)
			assert.Equal(t, c.want, got)
			assert.Equal(t, c.passed, got.Passed())
		})
	}
}

func TestNoArchitect_OffUnlessSet(t *testing.T) {
	set, issues := ParseYAML([]byte("tiers:\n  - name: a\n  - name: b\n    no_architect: true\n"))
	require.Empty(t, issues)
	assert.False(t, set[0].NoArchitect)
	assert.True(t, set[1].NoArchitect)

	again, issues := ParseYAML(MarshalYAML(set))
	require.Empty(t, issues)
	assert.Equal(t, set.Version(), again.Version(), "the editor shows what is stored")

	_, issues = ParseYAML([]byte("tiers:\n  - name: a\n    no_architect: yes please\n"))
	require.NotEmpty(t, issues)
}

// A stored result names the version of its set: a flag nobody uses must not
// change the version of every set.
func TestNoArchitect_OffKeepsTheVersion(t *testing.T) {
	plain := Set{{Name: "a", Describe: "A."}}
	assert.Equal(t, "5e96250243d5", plain.Version())
	plain[0].NoArchitect = true
	assert.NotEqual(t, "5e96250243d5", plain.Version())
}

func TestBuiltin_SmallWorkNeedsNoArchitect(t *testing.T) {
	var skip []string
	for _, tier := range Builtin() {
		if tier.NoArchitect {
			skip = append(skip, tier.Name)
		}
	}
	assert.Equal(t, []string{"fix", "addition"}, skip)
}

// builtinBefore is the built-in set as it was stored before no_architect.
func builtinBefore() Set {
	s := Builtin()
	for i := range s {
		s[i].NoArchitect = false
	}
	return s
}

// The guess let the task go without a review, and the diff says whether that was right.
func TestNeededReview(t *testing.T) {
	set := Set{{Name: "fix", NoArchitect: true}, {Name: "runtime"}}
	for name, c := range map[string]struct {
		actual Actual
		want   []string
	}{
		"as guessed":            {Actual{State: StateComplete, Names: []string{"fix"}}, nil},
		"more than guessed":     {Actual{State: StateComplete, Names: []string{"fix", "runtime"}}, []string{"runtime"}},
		"the diff is not read":  {Actual{State: StatePending, Names: []string{"runtime"}}, nil},
		"a tier that is gone":   {Actual{State: StateComplete, Names: []string{"old"}}, nil},
		"nothing in the change": {Actual{State: StateComplete}, nil},
	} {
		assert.Equal(t, c.want, NeededReview(&c.actual, set), name)
	}
}
