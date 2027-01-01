package tasktier

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestTests_RoundTrip(t *testing.T) {
	in := "tiers:\n  - name: docs\n    tests: \"\"\n  - name: fix\n    tests: npm test -- --changed\n    tests_cover: [docs]\n  - name: old\n"
	set, issues := ParseYAML([]byte(in))
	require.Empty(t, issues)
	require.NotNil(t, set[0].Tests)
	assert.Empty(t, *set[0].Tests, "no tests needed")
	assert.Equal(t, "npm test -- --changed", *set[1].Tests)
	assert.Equal(t, []string{"docs"}, set[1].TestsCover)
	assert.Nil(t, set[2].Tests, "the set says nothing")

	again, issues := ParseYAML(MarshalYAML(set))
	require.Empty(t, issues)
	assert.Equal(t, set, again)
}

func TestTests_OnlyASetThatUsesThemGetsAnotherVersion(t *testing.T) {
	none := ""
	assert.Equal(t, "47066d90099c", builtinBefore().Version(), "a set stored before the field keeps its version")
	assert.NotEqual(t, Set{{Name: "a"}}.Version(), Set{{Name: "a", Tests: &none}}.Version())
}

func TestTests_Refused(t *testing.T) {
	for in, want := range map[string]string{
		"tests:":                               "line 3: tests: has no value",
		"tests: [make, test]":                  "line 3: tests: must be a plain value",
		`tests: "a\nb"`:                        "line 3: tests: must be one line",
		"tests: echo `id`":                     "line 3: tests: must be one line without backticks",
		`tests: "make unit # quick"`:           "line 3: tests: must be one line",
		"tests: " + longName(201):              "line 3: tests: the command is longer than 200 bytes",
		"tests_cover: [b]":                     "tests_cover: needs a command in tests",
		"tests: make\n    tests_cover: [gone]": `line 4: tests_cover: "gone" is no other tier`,
		"tests: make\n    tests_cover: [a]":    `line 4: tests_cover: "a" is no other tier`,
		"tests: make\n    tests_cover: b":      "line 4: tests_cover: must be a list of tier names",
	} {
		_, issues := ParseYAML([]byte("tiers:\n  - name: a\n    " + in + "\n  - name: b\n"))
		require.NotEmpty(t, issues, in)
		assert.Contains(t, issues[0].String(), want)
	}
}

func longName(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = 'x'
	}
	return string(b)
}

func TestResolve_Tests(t *testing.T) {
	cmd := func(s string) *string { return &s }
	set := Set{
		{Name: "docs", Tests: cmd("")}, {Name: "fix", Tests: cmd("make quick")}, {Name: "small", Tests: cmd("make quick")},
		{Name: "contract", Tests: cmd("make all")}, {Name: "silent"},
		{Name: "wide", Tests: cmd("make wide"), TestsCover: []string{"fix", "small", "contract"}},
		{Name: "part", Tests: cmd("make part"), TestsCover: []string{"fix"}},
		{Name: "one", Tests: cmd("make one"), TestsCover: []string{"two"}}, {Name: "two", Tests: cmd("make two"), TestsCover: []string{"one"}},
		{Name: "unit", Tests: cmd("make unit")}, {Name: "integration", Tests: cmd("make integration"), TestsCover: []string{"unit"}},
		{Name: "full", Tests: cmd("make full"), TestsCover: []string{"integration"}},
		{Name: "around", Tests: cmd("make around"), TestsCover: []string{"one", "unit"}},
	}
	actual := func(names ...string) *Values { return &Values{Actual: Actual{State: StateComplete, Names: names}} }
	for name, tc := range map[string]struct {
		v     *Values
		want  *string
		rules bool // the project's own rules hold as well
	}{
		"a prediction counts before the diff is read": {&Values{Predicted: "fix"}, cmd("make quick"), false},
		"no tests needed":                             {actual("docs"), cmd(""), false},
		"none and some is some":                       {actual("docs", "fix"), cmd("make quick"), false},
		"the same command once":                       {actual("fix", "small"), cmd("make quick"), false},
		"every different command":                     {actual("fix", "contract"), cmd("(make quick) && (make all)"), false},
		"the widest only":                             {actual("fix", "contract", "wide"), cmd("make wide"), false},
		"covers one of the two that name the command": {actual("fix", "small", "part"), cmd("(make quick) && (make part)"), false},
		"two that cover each other leave one":         {actual("one", "two"), cmd("make two"), false},
		"a chain, the widest first":                   {actual("full", "integration", "unit"), cmd("make full"), false},
		"a chain, the widest last":                    {actual("unit", "integration", "full"), cmd("make full"), false},
		"a chain, the widest in the middle":           {actual("integration", "full", "unit"), cmd("make full"), false},
		"a chain through a tier that is not changed":  {actual("full", "unit"), cmd("make full"), false},
		"a cycle that a wider one covers":             {actual("one", "around", "two"), cmd("make around"), false},
		"next to a tier that says nothing":            {actual("contract", "silent"), cmd("make all"), true},
		"next to a name that left the set":            {actual("contract", "gone"), cmd("make all"), true},
		"none needed next to one that says nothing":   {actual("docs", "silent"), nil, false},
		"only a tier that says nothing":               {actual("silent"), nil, false},
		"no tier":                                     {&Values{}, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			got := Resolve(tc.v, set, true)
			assert.Equal(t, tc.want, got.Tests)
			assert.Equal(t, tc.rules, got.TestsRules, "the project's own rules as well")
		})
	}
}

func TestTests_StoredWithTheSet(t *testing.T) {
	cmd, none := "make quick", ""
	in := Tier{Name: "a", Tests: &cmd}
	for _, in.Tests = range []*string{&cmd, &none, nil} {
		raw, err := bson.Marshal(in)
		require.NoError(t, err)
		var out Tier
		require.NoError(t, bson.Unmarshal(raw, &out))
		assert.Equal(t, in.Tests, out.Tests)
	}
}

func TestEffective_TestsScope(t *testing.T) {
	cmd, none := "make quick", ""
	set := Set{{Name: "docs", Tests: &none}, {Name: "fix", Tests: &cmd}, {Name: "silent"}}
	for want, mixes := range map[string][][]string{
		TestsNone:      {{"docs"}},
		TestsCommand:   {{"fix"}, {"docs", "fix"}},
		TestsByProject: {{"silent"}, {"docs", "silent"}, {"fix", "silent"}, {"fix", "gone"}, nil},
	} {
		for _, names := range mixes {
			eff := Resolve(&Values{Actual: Actual{State: StateComplete, Names: names}}, set, true)
			assert.Equal(t, want, eff.TestsScope(), "%v", names)
		}
	}
}
