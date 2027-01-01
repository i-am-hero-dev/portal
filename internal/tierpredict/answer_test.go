package tierpredict

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/tasktier"
)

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
		{"one part is not a split", `{"split":[{"id":"a","title":"t","tier":"fix"}]}`, "2 to 4 parts", "", 0},
		{"a split", `{"split":[{"id":"a","title":"colour","tier":"fix"},{"id":"b","title":"ci","tier":"infra","after":["a"]}],"reason":"two kinds of work"}`, "", "", 2},
		{"a tier with an empty split", `{"tier":"fix","split":[],"reason":"r"}`, "not both", "", 0},
		{"an empty split alone", `{"split":[],"reason":"r"}`, "2 to 4 parts", "", 0},
		{"a tier without a reason", `{"tier":"fix"}`, "reason", "", 0},
		{"after and covers are dropped, not refused", `{"split":[{"id":"a","title":"x","tier":"fix","after":["b"],"covers":"c"},{"id":"b","title":"y","tier":"fix","after":["a"]}],"reason":"r"}`, "", "", 2},
		{"part with unknown tier", `{"split":[{"id":"a","title":"x","tier":"fix"},{"id":"b","title":"y","tier":"cicd"}]}`, `tier "cicd"`, "", 0},
		{"part with a split tier", `{"split":[{"id":"a","title":"x","tier":"fix"},{"id":"b","title":"y","tier":"multi"}]}`, "needs a split itself", "", 0},
		{"duplicate ids", `{"split":[{"id":"a","title":"x","tier":"fix"},{"id":"a","title":"y","tier":"fix"}]}`, "used twice", "", 0},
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
	assert.Contains(t, err.Error(), "2 to 4 parts")
}

func TestClip_MarksTheCutAtAWordBoundary(t *testing.T) {
	assert.Equal(t, "short", clip("short", 10))
	assert.Equal(t, "the quick brown…", clip("the quick brown fox jumps", 18))
}

// The fields the prompt does not ask for are dropped from a fresh answer, so
// a model that adds them cannot make it longer.
func TestParseAnswer_DropsCoversAndAfter(t *testing.T) {
	a, err := ParseAnswer(`{"split":[{"id":"a","title":"x","tier":"fix","after":["b"],"covers":"c"},{"id":"b","title":"y","tier":"infra","after":["a"]}],"reason":"r"}`, tasktier.Builtin())
	require.NoError(t, err)
	for _, p := range a.Parts {
		assert.Empty(t, p.After)
		assert.Empty(t, p.Covers)
	}
}

// The longest answer the parser keeps (4 parts with the longest id, title and
// tier name, and the longest reason, all of them multi-byte text) fits under
// the output cap even at one token per character, which is far worse than any
// real tokenizer does; so an answer that is valid is never cut off by the cap.
func TestAnswer_LongestValidAnswerFitsUnderTheTokenCap(t *testing.T) {
	longTier := strings.Repeat("t", 32)
	set := tasktier.Set{{Name: longTier}, {Name: "fix"}}
	title := strings.Repeat("ї", maxTitleRunes)
	parts := make([]string, 0, maxParts)
	for i := 0; i < maxParts; i++ {
		parts = append(parts, `{"id":"p`+string(rune('a'+i))+`xxxxxx","title":"`+title+`","tier":"`+longTier+`"}`)
	}
	reply := `{"split":[` + strings.Join(parts, ",") + `],"reason":"` + strings.Repeat("ї", maxReasonRunes) + `"}`
	a, err := ParseAnswer(reply, set)
	require.NoError(t, err)
	assert.Len(t, a.Parts, maxParts)
	assert.Less(t, utf8.RuneCountInString(reply), maxTokens, "one token per character is the worst case")
}
