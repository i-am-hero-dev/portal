package tasktier

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseYAML_FlagsOffUnlessSet(t *testing.T) {
	set, issues := ParseYAML([]byte("tiers:\n  - name: fix\n    describe: A fix.\n"))
	require.Empty(t, issues)
	require.Len(t, set, 1)
	assert.False(t, set[0].Split)
	assert.False(t, set[0].Automerge)
	assert.False(t, set[0].PersonCheck)
}

func TestParseYAML_NumbersAreNames(t *testing.T) {
	set, issues := ParseYAML([]byte("tiers:\n  - name: 1\n  - name: \"2\"\n"))
	require.Empty(t, issues)
	assert.Equal(t, []string{"1", "2"}, set.Names())
}

func TestParseYAML_Flags(t *testing.T) {
	set, issues := ParseYAML([]byte("tiers:\n  - name: a\n    split: true\n    automerge: true\n    person_check: true\n"))
	require.Empty(t, issues)
	assert.True(t, set[0].Split && set[0].Automerge && set[0].PersonCheck)
}

func TestParseYAML_Errors(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string // substring of the first issue's String()
	}{
		{"empty file", "", "at least one tier"},
		{"empty list", "tiers: []\n", "at least one tier"},
		{"no tiers key", "other: 1\n", "unknown key"},
		{"duplicate name", "tiers:\n  - name: a\n  - name: a\n", "line 3: name: duplicate tier name"},
		{"unknown key in tier", "tiers:\n  - name: a\n    automerg: true\n", "line 3: automerg: unknown key"},
		{"unknown top key", "tiers:\n  - name: a\nextra: 1\n", "line 3: extra: unknown key"},
		{"bad glob", "tiers:\n  - name: a\n    paths:\n      - \"a/[\"\n", "line 4: paths: bad glob"},
		{"leading slash", "tiers:\n  - name: a\n    paths: [\"/docs/**\"]\n", "leading /"},
		{"bad name", "tiers:\n  - name: Fix Me\n", "not a valid name"},
		{"missing name", "tiers:\n  - describe: x\n", "missing name"},
		{"flag not bool", "tiers:\n  - name: a\n    automerge: yes please\n", "must be true or false"},
		{"flag as number", "tiers:\n  - name: a\n    automerge: 1\n", "must be true or false"},
		{"repeated key", "tiers:\n  - name: a\n    name: b\n", "key given twice"},
		{"broken yaml", "tiers: [\n", "not valid YAML"},
		{"too big", strings.Repeat("#", MaxFileBytes+1), "larger than"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			set, issues := ParseYAML([]byte(tt.in))
			assert.Nil(t, set)
			require.NotEmpty(t, issues)
			assert.Contains(t, issues[0].String(), tt.want)
		})
	}
}

func TestParseYAML_ReportsEveryIssue(t *testing.T) {
	_, issues := ParseYAML([]byte("tiers:\n  - name: a\n    nope: 1\n  - name: b\n    split: maybe\n"))
	assert.Len(t, issues, 2)
}

func TestMarshalYAML_RoundTrip(t *testing.T) {
	want := Builtin()
	got, issues := ParseYAML(MarshalYAML(want))
	require.Empty(t, issues)
	assert.Equal(t, want, got)
	assert.Contains(t, string(MarshalYAML(Set{{Name: "1"}})), `name: "1"`, "a numeric name stays a string")
}

func TestVersion(t *testing.T) {
	a, b := Builtin(), Builtin()
	assert.Equal(t, a.Version(), b.Version())
	b[0].Automerge = false
	assert.NotEqual(t, a.Version(), b.Version())
}

func TestBuiltin_IsACopyAndOnlyContractNeedsAPerson(t *testing.T) {
	a := Builtin()
	a[6].PersonCheck = false
	a[0].Name = "changed"
	b := Builtin()
	assert.Equal(t, []string{"fix", "addition", "multi", "security", "infra", "runtime", "contract"}, b.Names())
	for _, tier := range b {
		assert.Equal(t, tier.Name == "contract", tier.PersonCheck, tier.Name)
	}
	infra, _ := b.Find("infra")
	assert.Equal(t, []string{"infra"}, b.Matches(".github/workflows/ci.yml")[:1])
	assert.Contains(t, infra.Paths, "deploy/**")
	assert.Contains(t, b.Matches("db/migrations/1.sql"), "contract")
	assert.NotContains(t, b.Matches("internal/mcpserver/tools_task.go"), "contract", "tool files are not contract paths")
	assert.Empty(t, Validate(b))
}

func TestMatches_Globs(t *testing.T) {
	set := Set{{Name: "x", Paths: []string{"**/migrations/**", ".github/**"}}, {Name: "y", Paths: []string{"**/*.sql"}}, {Name: "z"}}
	tests := []struct {
		file string
		want []string
	}{
		{"db/migrations/1.sql", []string{"x", "y"}},
		{"migrations/2.sql", []string{"x", "y"}},
		{".github/workflows/ci.yml", []string{"x"}},
		{"Migrations/3.sql", []string{"y"}},
		{"README.md", nil},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, set.Matches(tt.file), tt.file)
	}
}

// "unknown" is the list filters' word for a tier not known for gating, so a
// tier cannot take it as its name.
func TestValidate_UnknownIsReserved(t *testing.T) {
	issues := Validate(Set{{Name: "unknown", Describe: "x"}})
	require.Len(t, issues, 1)
	assert.Contains(t, issues[0].Message, "reserved")
}
