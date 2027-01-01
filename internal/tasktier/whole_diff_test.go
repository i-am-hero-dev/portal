package tasktier

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const wholeFile = `tiers:
  - name: runtime
  - name: docs
    paths: ["docs/**"]
  - name: text
    paths: ["**/*.md", "LICENSE"]
    whole_diff: true
    unmatched: runtime
`

func wholeSet(t *testing.T) Set {
	t.Helper()
	set, issues := ParseYAML([]byte(wholeFile))
	require.Empty(t, issues)
	return set
}

func TestClassify_WholeDiff(t *testing.T) {
	for name, tc := range map[string]struct {
		files []string
		names []string
		text  []string
	}{
		"texts only":                      {[]string{"a/b.md", "LICENSE", "README.md", "README.md"}, []string{"text"}, []string{"LICENSE", "README.md", "a/b.md"}},
		"texts and code":                  {[]string{"README.md", "a.go"}, nil, nil},
		"code first":                      {[]string{"a.go", "README.md"}, nil, nil},
		"code renamed to a text":          {[]string{"a.go", "a.md"}, nil, nil},
		"a text renamed to code":          {[]string{"a.md", "a.go"}, nil, nil},
		"another tier keeps its own hits": {[]string{"docs/x.md", "a.go"}, []string{"docs"}, nil},
		"both hit":                        {[]string{"docs/x.md"}, []string{"docs", "text"}, []string{"docs/x.md"}},
		"no file":                         {nil, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := Classify(tc.files, wholeSet(t))

			assert.Equal(t, tc.names, got.Names)
			assert.Equal(t, tc.text, got.Files["text"])
		})
	}
}

func TestResolve_WholeDiffGuess(t *testing.T) {
	set := wholeSet(t)
	got := Classify([]string{"README.md", "a.go"}, set)
	v := Values{Predicted: "text", Actual: Actual{State: StateComplete, Names: got.Names, Version: set.Version()}}

	assert.Equal(t, []string{"runtime"}, Resolve(&v, set, true).Names)

	v.Owner = "text"
	assert.Equal(t, []string{"text"}, Resolve(&v, set, true).Names)
}

func TestParse_WholeDiff(t *testing.T) {
	set := wholeSet(t)
	again, issues := ParseYAML(MarshalYAML(set))
	require.Empty(t, issues)
	assert.Equal(t, set, again)
	assert.True(t, again[2].WholeDiff)

	for name, file := range map[string]string{
		"without paths":  "tiers:\n  - name: text\n    whole_diff: true\n",
		"empty paths":    "tiers:\n  - name: text\n    paths: []\n    whole_diff: true\n",
		"not true/false": "tiers:\n  - name: text\n    paths: [a]\n    whole_diff: yes please\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, issues := ParseYAML([]byte(file))

			require.Len(t, issues, 1)
			assert.Equal(t, "whole_diff", issues[0].Key)
			assert.Equal(t, strings.Count(file, "\n"), issues[0].Line)
		})
	}

	off, issues := ParseYAML([]byte("tiers:\n  - name: text\n    paths: [a]\n    whole_diff: false\n"))
	require.Empty(t, issues)
	without, issues := ParseYAML([]byte("tiers:\n  - name: text\n    paths: [a]\n"))
	require.Empty(t, issues)
	assert.Equal(t, without.Version(), off.Version())
	assert.NotContains(t, string(MarshalYAML(off)), "whole_diff")
	raw, err := json.Marshal(without)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "whole_diff")
}
