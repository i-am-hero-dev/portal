package reaction

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Two commits can begin with the same digits, in one repo or in two, and what the task has
// on record does not tell that there is no other. No short id starts a review.
func TestAShortIDStartsNoReview(t *testing.T) {
	twin := shaA[:8] + shaB[8:]
	at := func(repo, sha string) deliverymodel.Commit { return deliverymodel.Commit{Repo: repo, SHA: sha} }
	shop, site := "acme/shop", "acme/site"
	for name, tc := range map[string]struct {
		repos []string
		has   []deliverymodel.Commit
	}{
		"no push is known":                        {[]string{shop}, nil},
		"the task has the only one GitHub names":  {[]string{shop}, []deliverymodel.Commit{at(shop, shaA)}},
		"the link says one repo, the record both": {[]string{shop, site}, []deliverymodel.Commit{at(shop, shaA), at(site, twin)}},
		"the task has only the one elsewhere":     {[]string{shop, site}, []deliverymodel.Commit{at(site, twin)}},
		"the same, the other repo first":          {[]string{site, shop}, []deliverymodel.Commit{at(site, twin)}},
	} {
		link := "https://github.com/acme/shop/commit/"
		plan := func(sha string) (*world, error) {
			w := &world{
				every: true, repos: tc.repos, commits: map[string][]Commit{shop: {{SHA: shaA}}, site: {{SHA: twin}}},
				report: handOver(taskmodel.CommitRef{SHA: sha, URL: link + sha}), record: &deliverymodel.Delivery{Commits: tc.has},
			}
			_, err := w.planner().Plan(t.Context(), demoTask(), "alice", nil, false)
			return w, err
		}
		for _, short := range []string{shaA[:8], shaA[:39]} {
			w, err := plan(short)
			require.ErrorIs(t, err, ErrNoCommit, name)
			require.ErrorContains(t, err, "report the full id", name)
			assert.Empty(t, w.stored, name)
		}
		w, err := plan(shaA)
		require.NoError(t, err, name)
		require.Len(t, w.stored, 1, name)
		assert.Equal(t, shaA, w.stored[0].SHA, "%s: the linked one", name)
		assert.Equal(t, shop, w.stored[0].Repo, name)
	}
}
