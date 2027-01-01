package tasktier

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const reactionTier = "tiers:\n  - name: infra\n    reactions:\n"

func TestParseYAML_ReactionIsAdvisoryByDefault(t *testing.T) {
	set, issues := ParseYAML([]byte(reactionTier + "      - review: codex\n      - review: security\n        holds: both\n"))
	require.Empty(t, issues)
	assert.Equal(t, []Reaction{{Review: ReviewCodex, Holds: HoldsNone}, {Review: ReviewSecurity, Holds: HoldsBoth}}, set[0].Reactions)
}

func TestParseYAML_EveryReactionValue(t *testing.T) {
	for _, review := range []string{"check", "security", "codex"} {
		for _, holds := range []string{"none", "merge", "close", "both"} {
			set, issues := ParseYAML([]byte(reactionTier + "      - {review: " + review + ", holds: " + holds + "}\n"))
			require.Empty(t, issues, review+" "+holds)
			assert.Equal(t, []Reaction{{Review: review, Holds: holds}}, set[0].Reactions)
		}
	}
}

func TestParseYAML_ReactionErrors(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"unknown kind", "      - review: deploy\n", `line 4: review: "deploy" is not allowed (one of: check, security, codex)`},
		{"unknown holds", "      - review: check\n        holds: all\n", `line 5: holds: "all" is not allowed (one of: none, merge, close, both)`},
		{"empty holds", "      - review: check\n        holds:\n", `line 5: holds: "" is not allowed`},
		{"unknown key", "      - review: check\n        hold: merge\n", "line 5: hold: unknown key in a reaction (allowed: review, holds)"},
		{"repeated key", "      - review: check\n        review: codex\n", "line 5: review: key given twice"},
		{"no review", "      - holds: merge\n", "line 4: review: missing review"},
		{"plain item", "      - codex\n", "line 4: reactions: each reaction must be a mapping"},
		{"not a value", "      - review: [check]\n", "line 4: review: must be a plain value"},
		{"one too many", strings.Repeat("      - review: check\n", MaxReactions+1), "line 12: reactions: a tier can have at most 8 reactions"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			set, issues := ParseYAML([]byte(reactionTier + tt.in))
			assert.Nil(t, set)
			require.Len(t, issues, 1)
			assert.Contains(t, issues[0].String(), tt.want)
		})
	}
	_, issues := ParseYAML([]byte("tiers:\n  - name: infra\n    reactions: codex\n"))
	require.Len(t, issues, 1)
	assert.Equal(t, "line 3: reactions: must be a list", issues[0].String())
	_, issues = ParseYAML([]byte(reactionTier + strings.Repeat("      - review: check\n", MaxReactions)))
	assert.Empty(t, issues, "eight are allowed")
}

// A set that did not come from a text is held to the same rules.
func TestValidate_Reactions(t *testing.T) {
	assert.Empty(t, Validate(Set{{Name: "a", Reactions: []Reaction{{Review: ReviewCheck, Holds: HoldsNone}}}}))
	assert.Len(t, Validate(Set{{Name: "a", Reactions: []Reaction{{Review: "deploy", Holds: ""}}}}), 2)
}

func TestVersion_Reactions(t *testing.T) {
	plain := builtinBefore()
	assert.Equal(t, "47066d90099c", plain.Version(), "sets stored before reactions existed keep their version")
	for _, tier := range plain {
		assert.Empty(t, tier.Reactions, "the built-in set carries none")
	}
	seen := map[string]bool{plain.Version(): true}
	for _, r := range []Reaction{{ReviewCheck, HoldsNone}, {ReviewCheck, HoldsMerge}, {ReviewCodex, HoldsMerge}} {
		s := builtinBefore()
		s[0].Reactions = []Reaction{r}
		assert.False(t, seen[s.Version()], "%v", r)
		seen[s.Version()] = true
	}
	empty, issues := ParseYAML([]byte("tiers:\n  - name: a\n    reactions: []\n"))
	require.Empty(t, issues)
	assert.Equal(t, Set{{Name: "a"}}.Version(), empty.Version(), "an empty list is no reaction")
	short, _ := ParseYAML([]byte(reactionTier + "      - review: codex\n"))
	long, _ := ParseYAML([]byte(reactionTier + "      - review: codex\n        holds: none\n"))
	assert.Equal(t, short.Version(), long.Version(), "the default written out is the same set")
}

func TestReactions_RoundTripAndClone(t *testing.T) {
	want := Set{{Name: "a", Reactions: []Reaction{{ReviewCodex, HoldsMerge}, {ReviewCheck, HoldsNone}}}}
	got, issues := ParseYAML(MarshalYAML(want))
	require.Empty(t, issues)
	assert.Equal(t, want, got)
	assert.NotContains(t, string(MarshalYAML(Builtin())), "reactions")

	c := want.Clone()
	c[0].Reactions[0].Holds = HoldsBoth
	assert.Equal(t, HoldsMerge, want[0].Reactions[0].Holds)
}
