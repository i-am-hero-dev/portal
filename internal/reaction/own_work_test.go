package reaction

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// The pull request of another task's branch that carries a commit of DEMO-1: its head is
// not DEMO-1's work, so no review of DEMO-1 is planned there. Its own branch's head is.
func TestOpenHeads_NotTheHeadOfAnotherTaskBranch(t *testing.T) {
	foreign := deliverymodel.PR{Repo: "acme/app", Number: 2, Branch: "hero/DEMO-2", State: deliverymodel.PROpen, HeadSHA: strings.Repeat("h", 40), Work: strings.Repeat("w", 40)}
	rec := &deliverymodel.Delivery{TaskKey: "DEMO-1", PRs: []deliverymodel.PR{foreign}}
	work := Head{Repo: "acme/app", SHA: foreign.Work}
	assert.Equal(t, []Head{work}, openHeads(rec, nil), "its own last commit there, not the head")

	// Unless DEMO-1's own report names that head.
	assert.Equal(t, []Head{{Repo: "acme/app", SHA: foreign.HeadSHA}}, openHeads(rec, nil, foreign.HeadSHA))

	// A pull request that only mentions the task carries none of its work.
	mention := foreign
	mention.Work = ""
	assert.Empty(t, openHeads(&deliverymodel.Delivery{TaskKey: "DEMO-1", PRs: []deliverymodel.PR{mention}}, nil))

	own := deliverymodel.PR{Repo: "acme/app", Number: 1, Branch: "hero/DEMO-1", State: deliverymodel.PROpen, HeadSHA: strings.Repeat("a", 40)}
	rec.PRs = append(rec.PRs, own)
	assert.Equal(t, []Head{work, {Repo: "acme/app", SHA: own.HeadSHA}}, openHeads(rec, nil))
}

// The gate asks for a review of DEMO-1's own last commit in another task's open pull
// request, also when no hand-over named it, and an ok there is enough.
func TestHoldsClose_TheTaskOwnCommitInAnotherPullRequest(t *testing.T) {
	foreign := deliverymodel.PR{Repo: "Acme/Shop", Number: 2, Branch: "hero/DEMO-2", State: deliverymodel.PROpen, HeadSHA: shaB, Work: shaA, Commits: []string{shaA, shaB}}
	w := func() *world {
		return &world{every: true, repos: []string{"acme/shop"}, record: &deliverymodel.Delivery{TaskKey: "DEMO-1", PRs: []deliverymodel.PR{foreign}}}
	}
	g, _ := gateOf(w())
	why, err := g.HoldsClose(t.Context(), demoTask())
	require.NoError(t, err)
	assert.Contains(t, why, shaA[:8])

	g, _ = gateOf(w(), rec(shaA, StateOK))
	why, err = g.HoldsClose(t.Context(), demoTask())
	require.NoError(t, err)
	assert.Empty(t, why)
}

// The planner reviews DEMO-1's own last commit in another task's open pull request, not
// its head, also when the hand-over named no commit.
func TestPlan_TheTaskOwnCommitInAnotherPullRequest(t *testing.T) {
	w := &world{
		every: true, repos: []string{"acme/shop"}, report: handOver(),
		commits: map[string][]Commit{"acme/shop": {{SHA: shaA}, {SHA: shaB}}},
		record: &deliverymodel.Delivery{TaskKey: "DEMO-1", PRs: []deliverymodel.PR{
			{Repo: "Acme/Shop", Number: 2, Branch: "hero/DEMO-2", State: deliverymodel.PROpen, HeadSHA: shaB, Work: shaA, Commits: []string{shaA, shaB}},
		}},
	}
	got, err := w.planner().Plan(t.Context(), demoTask(), "alice", nil, true)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, shaA, got[0].SHA)
}

// The hand-over named the head h of another task's pull request, and h was reviewed and
// accepted: that covers the task's own commit w below it too, also under a security review.
func TestHoldsClose_AReportedHeadCoversTheTaskOwnCommit(t *testing.T) {
	foreign := deliverymodel.PR{Repo: "Acme/Shop", Number: 2, Branch: "hero/DEMO-2", State: deliverymodel.PROpen, HeadSHA: shaB, Work: shaA, Commits: []string{shaA, shaB}}
	for name, w := range map[string]*world{
		"check":    {every: true},
		"security": {gates: true, reactions: []tasktier.Reaction{{Review: tasktier.ReviewSecurity, Holds: tasktier.HoldsClose}}},
	} {
		t.Run(name, func(t *testing.T) {
			w.repos, w.report = []string{"acme/shop"}, handOver(taskmodel.CommitRef{SHA: shaB})
			w.record = &deliverymodel.Delivery{TaskKey: "DEMO-1", PRs: []deliverymodel.PR{foreign}}
			ok := rec(shaB, StateOK)
			if name == "security" {
				ok.Review = tasktier.ReviewSecurity
			}
			g, _ := gateOf(w, ok)
			why, err := g.HoldsClose(t.Context(), demoTask())
			require.NoError(t, err)
			assert.Empty(t, why)
		})
	}
}
