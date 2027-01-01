package reaction

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func openPR(n int, sha string) deliverymodel.PR {
	return deliverymodel.PR{Repo: "Acme/Shop", Number: n, State: deliverymodel.PROpen, Branch: "hero/DEMO-1", HeadSHA: sha}
}

func TestAReportWithoutCommitsLeavesTheOpenPR(t *testing.T) {
	w := &world{
		every: true, repos: []string{"acme/shop"}, report: handOver(),
		commits: map[string][]Commit{"acme/shop": {{SHA: shaA}, {SHA: shaB}}},
		record: &deliverymodel.Delivery{PRs: []deliverymodel.PR{
			{Repo: "Acme/Shop", Number: 1, State: "closed", HeadSHA: shaB}, {Repo: "Acme/Shop", Number: 2, State: deliverymodel.PROpen, Branch: "hero/DEMO-1", HeadSHA: shaA},
		}},
	}
	got, err := w.planner().Plan(t.Context(), demoTask(), "alice", nil, true)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, shaA, got[0].SHA)
}

// Each open PR is merged by itself, so each head has its own review.
func TestTwoOpenPRsOfOneRepoGetTwoReviews(t *testing.T) {
	w := &world{
		every: true, repos: []string{"acme/shop"}, report: handOver(taskmodel.CommitRef{SHA: shaA}, taskmodel.CommitRef{SHA: shaB}),
		commits: map[string][]Commit{"acme/shop": {{SHA: shaA, At: noon}, {SHA: shaB, At: noon.Add(time.Minute)}}},
		record:  &deliverymodel.Delivery{PRs: []deliverymodel.PR{openPR(1, shaA), openPR(2, shaB)}},
	}
	task := demoTask()
	got, err := w.planner().Plan(t.Context(), task, "alice", nil, true)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, []string{shaA}, got[0].Commits)
	assert.Equal(t, []string{shaB}, got[1].Commits)
	assert.False(t, got[0].Stale || got[1].Stale, "one does not replace the other")

	// Sent back, it holds what it held: the end of the other pull request does not
	// take its place.
	w.stored[0].State = StateBack
	got, err = w.planner().Plan(t.Context(), task, "alice", nil, true)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.False(t, w.stored[0].Stale)

	// Fixed, while GitHub's word about the push is on its way: the old round is over.
	w.record.PRs, w.stored[1].State = w.record.PRs[:1], StateOK
	p := w.planner()
	p.GitHub = &pushedWorld{github: map[int]deliverymodel.Live{1: {SHA: shaB, State: deliverymodel.PROpen}}}
	_, err = p.Plan(t.Context(), task, "alice", nil, true)
	require.NoError(t, err)
	assert.True(t, w.stored[0].Stale)
}

func TestAMissingCommitHoldsTheOthersUpOnlyForAWhile(t *testing.T) {
	w := &world{
		every: true, repos: []string{"acme/shop"}, report: handOver(taskmodel.CommitRef{SHA: shaB}),
		commits: map[string][]Commit{"acme/shop": {{SHA: shaA}}},
		record:  &deliverymodel.Delivery{PRs: []deliverymodel.PR{openPR(1, shaA)}},
	}
	got, err := w.planner().Plan(t.Context(), demoTask(), "alice", nil, true)
	require.ErrorIs(t, err, ErrNoCommit)
	assert.Empty(t, got)
	got, err = w.planner().Plan(t.Context(), demoTask(), "alice", nil, false)
	require.ErrorIs(t, err, ErrNoCommit, "it is still said")
	require.Len(t, got, 1)
	assert.Equal(t, shaA, got[0].SHA)
}
