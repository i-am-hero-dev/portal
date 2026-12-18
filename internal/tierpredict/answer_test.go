package tierpredict

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/tasktier"
)

// longParts is 8 parts with the longest titles, covers and ids, each waiting
// for all the earlier ones: more than a question can carry.
var longParts = func() string {
	ids := []string{"p0xxxxxx", "p1xxxxxx", "p2xxxxxx", "p3xxxxxx", "p4xxxxxx", "p5xxxxxx", "p6xxxxxx", "p7xxxxxx"}
	ps := make([]string, 0, len(ids))
	for i, id := range ids {
		after := make([]string, 0, i)
		for _, a := range ids[:i] {
			after = append(after, `"`+a+`"`)
		}
		ps = append(ps, `{"id":"`+id+`","title":"`+strings.Repeat("t", 80)+`","tier":"fix","covers":"`+strings.Repeat("c", 100)+`","after":[`+strings.Join(after, ",")+`]}`)
	}
	return strings.Join(ps, ",")
}()

func TestParseAnswer(t *testing.T) {
	set := tasktier.Builtin()
	tests := []struct {
		name    string
		reply   string
		wantErr string
		tier    string
		parts   int
	}{
		{"a known name", `{"tier":"fix","reason":"small"}`, "", "fix", 0},
		{"fenced json", "```json\n{\"tier\":\"infra\",\"reason\":\"ci\"}\n```", "", "infra", 0},
		{"unknown name is refused", `{"tier":"cicd","reason":"x"}`, `"cicd" is not one of`, "", 0},
		{"a tier that must be split is refused as a single answer", `{"tier":"multi","reason":"r"}`, "must be split", "", 0},
		{"neither", `{"reason":"x"}`, "neither", "", 0},
		{"both", `{"tier":"fix","split":[{"id":"a"}]}`, "not both", "", 0},
		{"no json", `fix`, "not a JSON object", "", 0},
		{"one part is not a split", `{"split":[{"id":"a","title":"t","tier":"fix"}]}`, "2 to 8 parts", "", 0},
		{"a split", `{"split":[{"id":"a","title":"colour","tier":"fix"},{"id":"b","title":"ci","tier":"infra","after":["a"]}],"reason":"two kinds of work"}`, "", "", 2},
		{"a tier with an empty split", `{"tier":"fix","split":[],"reason":"r"}`, "not both", "", 0},
		{"an empty split alone", `{"split":[],"reason":"r"}`, "2 to 8 parts", "", 0},
		{"a tier without a reason", `{"tier":"fix"}`, "reason", "", 0},
		{"after lists a part twice", `{"split":[{"id":"a","title":"x","tier":"fix"},{"id":"b","title":"y","tier":"fix","after":["a","a"]}],"reason":"r"}`, "twice in after", "", 0},
		{"a split too long to show", `{"split":[` + longParts + `],"reason":"r"}`, "too long to show", "", 0},
		{"part with unknown tier", `{"split":[{"id":"a","title":"x","tier":"fix"},{"id":"b","title":"y","tier":"cicd"}]}`, `tier "cicd"`, "", 0},
		{"part with a split tier", `{"split":[{"id":"a","title":"x","tier":"fix"},{"id":"b","title":"y","tier":"multi"}]}`, "needs a split itself", "", 0},
		{"duplicate ids", `{"split":[{"id":"a","title":"x","tier":"fix"},{"id":"a","title":"y","tier":"fix"}]}`, "used twice", "", 0},
		{"after names a stranger", `{"split":[{"id":"a","title":"x","tier":"fix","after":["z"]},{"id":"b","title":"y","tier":"fix"}]}`, "not another part", "", 0},
		// S7: a cycle never becomes a proposal.
		{"cycle", `{"split":[{"id":"a","title":"x","tier":"fix","after":["b"]},{"id":"b","title":"y","tier":"fix","after":["a"]}]}`, "cycle", "", 0},
		{"self wait", `{"split":[{"id":"a","title":"x","tier":"fix","after":["a"]},{"id":"b","title":"y","tier":"fix"}]}`, "not another part", "", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a, err := ParseAnswer(tc.reply, set)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.tier, a.Tier)
			assert.Len(t, a.Parts, tc.parts)
		})
	}
}

func TestParseAnswer_TooManyParts(t *testing.T) {
	reply := `{"split":[`
	for i := 0; i < 9; i++ {
		if i > 0 {
			reply += ","
		}
		reply += `{"id":"p` + string(rune('a'+i)) + `","title":"t","tier":"fix"}`
	}
	_, err := ParseAnswer(reply+`]}`, tasktier.Builtin())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "2 to 8 parts")
}

func TestOrder_PutsDependenciesFirst(t *testing.T) {
	got, err := Order([]Part{{ID: "c", After: []string{"b"}}, {ID: "b", After: []string{"a"}}, {ID: "a"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b", "c"}, []string{got[0].ID, got[1].ID, got[2].ID})
}

func TestClip_MarksTheCutAtAWordBoundary(t *testing.T) {
	assert.Equal(t, "short", clip("short", 10))
	assert.Equal(t, "the quick brown…", clip("the quick brown fox jumps", 18))
}
