package views

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/tasktier"
)

func TestBlock_ShowsTheChecksOfATier(t *testing.T) {
	a := tasktier.Active{Source: tasktier.SourceUser, Gates: true, Set: tasktier.Set{{Name: "fix"}, {Name: "runtime", Checks: []string{tasktier.CheckScenarios}}}}
	html := rendered(t, blockBody("p1", &a))
	assert.Equal(t, 1, strings.Count(html, `data-testid="tier-checks"`))
	assert.NotContains(t, html, "the tier holds nothing")
	a.Gates = false
	assert.Contains(t, rendered(t, blockBody("p1", &a)), "tier gates are off: the tier holds nothing")

	set, issues := tasktier.ParseYAML([]byte("tiers:\n" + checksExample + "\n"))
	require.Empty(t, issues, "the example of the help sheet is one Save accepts")
	assert.Equal(t, []string{tasktier.CheckScenarios}, set[0].Checks)
	assert.Contains(t, rendered(t, TiersHelp("help-tiers")), "checks: [scenarios]")
}
