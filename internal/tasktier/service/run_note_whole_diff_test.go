package service

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/tasktier"
)

func TestRunNote_AWholeDiffTierSaysSo(t *testing.T) {
	set := tasktier.Set{{Name: "text", Paths: []string{"**/*.md"}, WholeDiff: true}}

	got := runNote(&tasktier.Effective{}, set, false, "")

	assert.Contains(t, got, "text (only when nothing else changes): **/*.md")
}

// A mixed diff of a task predicted to be a whole-diff tier still has its fallback tests,
// and a cut list of paths says that it is cut.
func TestRunNote_SaysTheFallbackAndACutList(t *testing.T) {
	none := ""
	set := tasktier.Set{
		{Name: "text", Paths: []string{"**/*.md"}, WholeDiff: true, Unmatched: "runtime", Tests: &none},
		{Name: "data", Paths: []string{"1", "2", "3", "4", "5", "6", "7"}, WholeDiff: true},
		{Name: "runtime"},
	}
	eff := &tasktier.Effective{Names: []string{"text"}, Tests: &none}

	got := runNote(eff, set, false, "text")

	assert.Contains(t, got, "fits only when every changed file matches its paths")
	assert.Contains(t, got, "When no tier's paths fit your diff, also run the tests of the tier runtime.")
	assert.Contains(t, got, "Paths of other tiers (not all of them: read the full rules in get_project)")
	assert.Contains(t, got, "1, 2, 3, 4, 5, 6 and 1 more")
}
