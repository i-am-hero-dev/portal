package views

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/tasktier"
)

func TestReviewsText_SaysWhatWaits(t *testing.T) {
	rs := []tasktier.Reaction{
		{Review: tasktier.ReviewSecurity, Holds: tasktier.HoldsMerge},
		{Review: tasktier.ReviewCheck, Holds: tasktier.HoldsBoth},
		{Review: tasktier.ReviewCodex, Holds: tasktier.HoldsNone},
	}
	assert.Equal(t, "security: merging waits · check: merging and closing wait · codex: advisory", reviewsText(rs, true))
	assert.Equal(t, "security: merging waits (tier gates are off: the tier holds nothing)", reviewsText(rs[:1], false))
	assert.Equal(t, "codex: advisory", reviewsText(rs[2:], false))
	assert.Equal(t, "check: closing waits", reviewsText([]tasktier.Reaction{{Review: tasktier.ReviewCheck, Holds: tasktier.HoldsClose}}, true))
	twice := []tasktier.Reaction{rs[0], {Review: tasktier.ReviewSecurity, Holds: tasktier.HoldsClose}}
	assert.Equal(t, "security: merging and closing wait", reviewsText(twice, true), "one review per kind, the strictest hold")
}

func TestBlock_ShowsTheReviewsOfATier(t *testing.T) {
	a := tasktier.Active{Source: tasktier.SourceUser, Gates: true, Set: tasktier.Set{
		{Name: "fix"},
		{Name: "contract", Reactions: []tasktier.Reaction{{Review: tasktier.ReviewSecurity, Holds: tasktier.HoldsMerge}}},
	}}
	html := rendered(t, blockBody("p1", &a))
	assert.Contains(t, html, "security: merging waits")
	assert.Equal(t, 1, strings.Count(html, `data-testid="tier-reactions"`), "a tier without reviews has no such line")
}

func TestBlock_ShowsTheTestsOfATier(t *testing.T) {
	cmd, none := `make test X="<b>"`, ""
	a := tasktier.Active{Source: tasktier.SourceUser, Set: tasktier.Set{{Name: "fix", Tests: &cmd}, {Name: "docs", Tests: &none}, {Name: "old"}}}
	html := rendered(t, blockBody("p1", &a))
	assert.Contains(t, html, `<code>make test X=&#34;&lt;b&gt;&#34;</code>`)
	assert.Equal(t, 2, strings.Count(html, `data-testid="tier-tests"`), "a tier that says nothing has no such line")

	set, issues := tasktier.ParseYAML([]byte("tiers:\n  - name: fix\n" + testsExample + "\n"))
	require.Empty(t, issues, "the example of the help sheet is one Save accepts")
	assert.Equal(t, "npm test -- --changed", *set[0].Tests)
}

// The example a person copies from the help sheet is a set Save accepts.
func TestTiersHelp_ExampleIsValid(t *testing.T) {
	set, issues := tasktier.ParseYAML([]byte("tiers:\n" + reactionsExample + "\n"))
	require.Empty(t, issues)
	assert.Equal(t, []tasktier.Reaction{
		{Review: tasktier.ReviewSecurity, Holds: tasktier.HoldsMerge},
		{Review: tasktier.ReviewCodex, Holds: tasktier.HoldsNone},
	}, set[0].Reactions)
	html := rendered(t, TiersHelp("help-tiers"))
	for _, word := range []string{"<b>check</b>", "<b>security</b>", "<b>codex</b>", "<b>none</b>", "<b>merge</b>", "<b>close</b>", "<b>both</b>", "- review: security"} {
		assert.Contains(t, html, word)
	}
}
