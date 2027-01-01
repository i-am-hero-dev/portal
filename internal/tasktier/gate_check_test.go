package tasktier

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseYAML_Checks(t *testing.T) {
	set, issues := ParseYAML([]byte("tiers:\n  - name: a\n    checks: [scenarios]\n  - name: b\n"))
	require.Empty(t, issues)
	assert.Equal(t, []string{CheckScenarios}, set[0].Checks)
	assert.Empty(t, set[1].Checks)

	again, issues := ParseYAML(MarshalYAML(set))
	require.Empty(t, issues)
	assert.Equal(t, set, again)
	c := set.Clone()
	c[0].Checks[0] = "x"
	assert.Equal(t, CheckScenarios, set[0].Checks[0])
}

func TestParseYAML_ChecksErrors(t *testing.T) {
	for in, want := range map[string]string{
		"    checks: scenarios\n":                             "line 3: checks: must be a list",
		"    checks:\n      - lint\n":                         `line 4: checks: "lint" is not allowed (one of: scenarios)`,
		"    checks: [Scenarios]\n":                           `line 3: checks: "Scenarios" is not allowed`,
		"    checks:\n      - scenarios\n      - scenarios\n": `line 5: checks: "scenarios" is there twice`,
		"    checks: [[scenarios]]\n":                         "line 3: checks: must be a plain value",
	} {
		set, issues := ParseYAML([]byte("tiers:\n  - name: a\n" + in))
		assert.Nil(t, set, in)
		require.NotEmpty(t, issues, in)
		assert.Contains(t, issues[0].String(), want)
	}
	assert.Len(t, Validate(Set{{Name: "a", Checks: []string{"lint"}}}), 1, "a set that came from no text")
}

func TestVersion_Checks(t *testing.T) {
	assert.Equal(t, "47066d90099c", builtinBefore().Version())
	with := Set{{Name: "a", Checks: []string{CheckScenarios}}}
	assert.NotEqual(t, Set{{Name: "a"}}.Version(), with.Version())
	assert.Equal(t, Set{{Name: "a"}}.Version(), Set{{Name: "a", Checks: []string{}}}.Version())
}

func TestChecksOf_JoinsTheTiersInForce(t *testing.T) {
	set := Set{{Name: "a"}, {Name: "b", Checks: []string{CheckScenarios}}, {Name: "c", Checks: []string{CheckScenarios}}}
	assert.Empty(t, set.ChecksOf([]string{"a", "gone"}))
	assert.Equal(t, []string{CheckScenarios}, set.ChecksOf([]string{"a", "b", "c"}))
}
