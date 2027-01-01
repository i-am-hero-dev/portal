package reaction

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
)

// askedAbout notes which commits GitHub was asked about.
type askedAbout struct {
	Commits
	about []string
}

func (a *askedAbout) Find(ctx context.Context, tenantID, repo, sha string) (Commit, error) {
	a.about = append(a.about, sha)
	return a.Commits.Find(ctx, tenantID, repo, sha)
}

func (a *askedAbout) Contains(ctx context.Context, tenantID, repo, head, sha string) (bool, error) {
	a.about = append(a.about, sha)
	return a.Commits.Contains(ctx, tenantID, repo, head, sha)
}

// The plan skips shaA, of a batch, and shaB, a head, of a closed pull request. With shaC
// approved the task may close, until one of them is work again.
func TestClosed_TheGateAcceptsWhatThePlanSkipped(t *testing.T) {
	for name, c := range map[string]struct {
		since func(w *pushedWorld)
		held  bool
	}{
		"nothing since": {since: func(*pushedWorld) {}},
		"opened again":  {func(w *pushedWorld) { w.record.PRs[0].State = deliverymodel.PROpen }, true},
		"landed on main": {func(w *pushedWorld) {
			w.onMain(shaA, "feat: prices (DEMO-1)")
		}, true},
		"under a head with its ok": {since: func(w *pushedWorld) {
			w.record.Commits = []deliverymodel.Commit{{Repo: "acme/shop", SHA: shaC, Prev: shaA}}
		}},
		"under a head without one": {func(w *pushedWorld) {
			w.record.Commits = []deliverymodel.Commit{{Repo: "acme/shop", SHA: shaD, Prev: shaA}}
			w.record.PRs[1].HeadSHA = shaD
		}, true},
		"reported after the close": {func(w *pushedWorld) {
			w.report.CreatedAt = w.now().Add(time.Hour)
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			w, seen := lookedAt(t)
			w.reports(shaA, shaB)
			w.offMain = true
			w.second(deliverymodel.PROpen, shaC)
			w.close(7)
			require.NoError(t, w.quietPlan(seen))
			require.Equal(t, []string{shaC}, w.planned())
			for _, r := range w.stored {
				r.State = StateOK
			}
			c.since(w)

			why, err := (&Gate{Records: w.world, Plan: w.planner()}).HoldsClose(t.Context(), w.task)

			require.NoError(t, err)
			if c.held { // the reported commit, or the head that has it
				assert.Contains(t, why, "has none yet")
			} else {
				assert.Empty(t, why)
			}
		})
	}
}

// The skipped commit is of one repo and all the eligible work of another.
func TestClosed_TheGateAcceptsASkipOfAnotherRepo(t *testing.T) {
	w, seen := lookedAt(t)
	w.reports(shaB, shaC)
	w.repos = append(w.repos, "acme/lib")
	w.commits["acme/lib"] = []Commit{{SHA: shaC, At: noon}}
	w.record.PRs = append(w.record.PRs, deliverymodel.PR{Repo: "acme/lib", Number: 8, Branch: "hero/DEMO-1", State: deliverymodel.PROpen, HeadSHA: shaC, At: noon})
	w.close(7)
	require.NoError(t, w.quietPlan(seen))
	require.Equal(t, []string{shaC}, w.planned())
	w.stored[0].State = StateOK

	why, err := (&Gate{Records: w.world, Plan: w.planner()}).HoldsClose(t.Context(), w.task)

	require.NoError(t, err)
	assert.Empty(t, why)
}
