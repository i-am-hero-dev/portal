package tags_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	agentmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/runner/tags"
)

func gitRoute(pattern, status string) agentmodel.Route {
	return agentmodel.Route{Kind: agentmodel.RouteGitRemote, Pattern: pattern, Status: status}
}

// EffectiveRepo is the rule both runs and task tiers use for "the project's repo".
func TestEffectiveRepo(t *testing.T) {
	for name, tc := range map[string]struct {
		def     string
		list    []agentmodel.Route
		repo    string
		several []string
		pending bool
		gone    bool
	}{
		"default wins over several":    {def: "a/x", list: []agentmodel.Route{gitRoute("github.com/a/x", ""), gitRoute("github.com/a/y", "")}, repo: "a/x"},
		"default removed from project": {def: "a/x", list: []agentmodel.Route{gitRoute("github.com/a/y", "")}, gone: true},
		"default with no route":        {def: "a/x", gone: true},
		"default still pending":        {def: "a/x", list: []agentmodel.Route{gitRoute("github.com/a/x", agentmodel.RouteStatusPending)}, pending: true},
		"default in other case":        {def: "A/X", list: []agentmodel.Route{gitRoute("github.com/a/x", "")}, repo: "a/x"},
		"only confirmed repo":          {list: []agentmodel.Route{gitRoute("github.com/a/x", "")}, repo: "a/x"},
		"no repo":                      {},
		"pending never counts":         {list: []agentmodel.Route{gitRoute("github.com/a/x", agentmodel.RouteStatusPending)}},
		"one confirmed, one pending":   {list: []agentmodel.Route{gitRoute("github.com/a/x", ""), gitRoute("github.com/a/y", agentmodel.RouteStatusPending)}, repo: "a/x"},
		"several, no default: no repo": {list: []agentmodel.Route{gitRoute("github.com/a/y", ""), gitRoute("github.com/a/x", "")}, several: []string{"a/x", "a/y"}},
	} {
		t.Run(name, func(t *testing.T) {
			c, err := tags.EffectiveRepo(context.Background(), routes{list: tc.list}, "p", tc.def)
			require.NoError(t, err)
			assert.Equal(t, tc.repo, c.Repo)
			assert.Equal(t, tc.several, c.Several)
			assert.Equal(t, tc.pending, c.DefaultPending)
			assert.Equal(t, tc.gone, c.DefaultGone)
		})
	}
}
