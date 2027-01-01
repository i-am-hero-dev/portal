package reaction

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// held asks the close gate, after every planned review got its ok.
func (w *pushedWorld) held() string {
	for _, r := range w.stored {
		r.State = StateOK
	}
	why, err := (&Gate{Records: w.world, Plan: w.planner()}).HoldsClose(w.t.Context(), w.task)
	require.NoError(w.t, err)
	return why
}

// A skip stands only for what the plan saw.
func TestClosed_ASkipExpires(t *testing.T) {
	for name, since := range map[string]func(w *pushedWorld){
		"reported again": func(w *pushedWorld) { w.report.ID = bson.NewObjectID() },
		"landed in another repo": func(w *pushedWorld) {
			w.repos = append(w.repos, "acme/lib")
			w.record.Commits = []deliverymodel.Commit{{Repo: "acme/lib", SHA: shaA, OnDefault: true}}
		},
		"its source opened again": func(w *pushedWorld) {
			w.record.PRs = append(w.record.PRs, deliverymodel.PR{Repo: "acme/shop", Number: 9, Branch: "hero/DEMO-1", State: deliverymodel.PRClosed, At: w.now()})
			w.record.PRs[0].State = deliverymodel.PROpen
		},
		"a head that no longer has it": func(w *pushedWorld) {
			w.record.PRs[1].OldHeads = []string{shaA}
			w.onMain(shaA, "feat: prices (DEMO-1)")
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, seen := lookedAt(t)
			w.reports(shaA)
			w.offMain = true
			w.second(deliverymodel.PROpen, shaC)
			w.close(7)
			require.NoError(t, w.quietPlan(seen))
			require.Equal(t, []string{shaC}, w.planned())
			require.Empty(t, w.held())

			since(w)

			assert.Contains(t, w.held(), "and commit ")
		})
	}
}

// A commit that only GitHub placed is nowhere in the record: what says that it is back is
// that a pull request it came from is not closed any more.
func TestClosed_ASkipNeedsItsSourcesClosed(t *testing.T) {
	report := &taskmodel.Comment{ID: bson.NewObjectID(), CreatedAt: noon}
	ref := &taskmodel.CommitRef{SHA: shaA}
	of := []Record{{Repo: "acme/shop", State: StateOK, Skipped: []Skip{{Repo: "acme/shop", SHA: shaA, Report: report.ID, PRs: []int{7}}}}}
	pr := func(n int, state string) deliverymodel.PR {
		return deliverymodel.PR{Repo: "acme/shop", Number: n, Branch: "hero/DEMO-1", State: state, At: noon.Add(time.Minute)}
	}
	rec := &deliverymodel.Delivery{TaskKey: "DEMO-1", PRs: []deliverymodel.PR{pr(7, deliverymodel.PRClosed), pr(8, deliverymodel.PRClosed)}}
	assert.True(t, skipped(of, rec, report, []string{"acme/shop"}, ref))

	rec.PRs[0] = pr(7, deliverymodel.PROpen)

	assert.False(t, skipped(of, rec, report, []string{"acme/shop"}, ref))
}

// The report links the commit to another confirmed repo than the one that has it.
func TestClosed_ASkipKeepsItsScope(t *testing.T) {
	report := &taskmodel.Comment{ID: bson.NewObjectID(), CreatedAt: noon}
	ref := &taskmodel.CommitRef{SHA: shaA, URL: "https://github.com/acme/lib/commit/" + shaA}
	both := []string{"acme/shop", "acme/lib"}
	for name, c := range map[string]struct {
		link  string
		repos []string
		since func(rec *deliverymodel.Delivery)
		holds bool
	}{
		"nothing since":               {link: "acme/lib", repos: both, holds: true},
		"linked repo confirmed since": {repos: both},
		"its repo removed":            {link: "acme/lib", repos: []string{"acme/lib"}},
		"on main of the repo that has it": {link: "acme/lib", repos: both, since: func(rec *deliverymodel.Delivery) {
			rec.Commits = []deliverymodel.Commit{{Repo: "acme/shop", SHA: shaA, OnDefault: true}}
		}},
		"merged under a head with its ok": {link: "acme/lib", repos: both, holds: true, since: func(rec *deliverymodel.Delivery) {
			rec.PRs = append(rec.PRs, deliverymodel.PR{Repo: "acme/shop", Number: 9, State: deliverymodel.PRMerged, HeadSHA: shaC, Commits: []string{shaA}})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			of := []Record{{Repo: "acme/shop", SHA: shaC, State: StateOK, Skipped: []Skip{{Repo: "acme/shop", SHA: shaA, Report: report.ID, Link: c.link, PRs: []int{7}}}}}
			rec := &deliverymodel.Delivery{TaskKey: "DEMO-1", PRs: []deliverymodel.PR{{Repo: "acme/shop", Number: 7, Branch: "hero/DEMO-1", State: deliverymodel.PRClosed, At: noon.Add(time.Minute)}}}
			if c.since != nil {
				c.since(rec)
			}

			assert.Equal(t, c.holds, skipped(of, rec, report, c.repos, ref))
		})
	}
}

// shaA was skipped as closed work, then pushed to the open pull request and forced out of it
// again, as its head or below it. It is nowhere now: nothing waits for its review.
func TestClosed_DiscardedWorkStaysOut(t *testing.T) {
	for name, below := range map[string]bool{"it was the head": false, "it was below the head": true} {
		t.Run(name, func(t *testing.T) {
			w, seen := lookedAt(t)
			w.reports(shaA)
			w.offMain = true
			w.second(deliverymodel.PROpen, shaC)
			w.close(7)
			require.NoError(t, w.quietPlan(seen))
			require.Equal(t, []string{shaC}, w.planned())

			w.record.PRs[1].OldHeads = []string{shaA}
			if below {
				w.record.PRs[1].OldHeads = []string{shaD}
				w.record.Commits = []deliverymodel.Commit{{Repo: "acme/shop", SHA: shaA, Start: true}, {Repo: "acme/shop", SHA: shaD, Prev: shaA}}
			}

			assert.Empty(t, w.held())
		})
	}
}

// The next head names shaA as its predecessor before the row of shaA is in the record.
func TestClosed_AKnownPredecessorHolds(t *testing.T) {
	w, seen := lookedAt(t)
	w.reports(shaA)
	w.offMain = true
	w.second(deliverymodel.PROpen, shaC)
	w.close(7)
	require.NoError(t, w.quietPlan(seen))
	require.Equal(t, []string{shaC}, w.planned())

	w.record.PRs[1].OldHeads, w.record.PRs[1].HeadSHA = []string{shaA}, shaD
	w.record.Commits = []deliverymodel.Commit{{Repo: "acme/shop", SHA: shaD, Prev: shaA}}
	assert.Contains(t, w.held(), "a1a1a1a1", "before the row of shaA")
	above := *w.stored[0]
	above.SHA, above.Skipped = shaD, nil
	w.stored = append(w.stored, &above)
	assert.NotContains(t, w.held(), "a1a1a1a1", "an ok above it speaks for it")
	w.stored = w.stored[:len(w.stored)-1]

	w.record.Commits = append(w.record.Commits, deliverymodel.Commit{Repo: "acme/shop", SHA: shaA, Start: true})
	assert.Contains(t, w.held(), "a1a1a1a1", "after it")
}

// The record has shaA only as an earlier head of an open pull request: GitHub says that the
// new head still has it, so it is read and not noted as closed work.
func TestClosed_AnEarlierHeadIsAskedAbout(t *testing.T) {
	w, seen := lookedAt(t)
	w.reports(shaA)
	w.offMain = true
	w.second(deliverymodel.PROpen, shaC)
	w.record.PRs[1].OldHeads = []string{shaA}
	w.close(7)

	require.NoError(t, w.quietPlan(seen))

	require.Equal(t, []string{shaC}, w.planned())
	assert.True(t, w.stored[0].names(shaA))
	assert.Empty(t, w.stored[0].Skipped)
}

// Merged by hand and its commit list not read yet: what it ever had may be what was merged.
func TestClosed_AMergeThatIsNotReadHolds(t *testing.T) {
	w, seen := lookedAt(t)
	w.reports(shaA)
	w.offMain = true
	w.second(deliverymodel.PROpen, shaC)
	w.close(7)
	require.NoError(t, w.quietPlan(seen))
	w.record.PRs[1].OldHeads, w.record.PRs[1].HeadSHA = []string{shaA}, shaD
	w.record.PRs[1].State = deliverymodel.PRMerged

	assert.Contains(t, w.held(), "and commit ")

	w.record.PRs[1].Commits = []string{shaD}
	assert.NotContains(t, w.held(), "a1a1a1a1")
}

func TestClosed_OnlyConfirmedReposCount(t *testing.T) {
	removed := deliverymodel.PR{Repo: "acme/old", Number: 3, Branch: "hero/DEMO-1", State: deliverymodel.PRClosed, HeadSHA: shaB, At: noon.Add(Grace)}

	t.Run("a link to a removed one excludes nothing", func(t *testing.T) {
		w, seen := lookedAt(t)
		w.reports()
		w.report.Report.Commits = []taskmodel.CommitRef{{SHA: shaB, URL: "https://github.com/acme/old/commit/" + shaB}}
		w.record.PRs = append(w.record.PRs, removed)
		w.onMain(shaB, "feat: prices (DEMO-1)")
		w.close(7)

		require.NoError(t, w.quietPlan(seen))

		assert.Equal(t, []string{shaB}, w.planned())
	})

	t.Run("its main keeps nothing", func(t *testing.T) {
		w, seen := lookedAt(t)
		w.reports(shaB)
		w.record.Commits = []deliverymodel.Commit{{Repo: "acme/old", SHA: shaB, OnDefault: true}}
		w.second(deliverymodel.PROpen, shaC)
		w.close(7)
		p := w.planner()
		asked := &askedAbout{Commits: p.Commits}
		p.Commits = asked

		_, err := p.Plan(t.Context(), w.task, "alice", seen, true)

		require.NoError(t, err)
		assert.Equal(t, []string{shaC}, w.planned())
		assert.NotContains(t, asked.about, shaB)
	})
}

// shaA came in one push with the head shaB, shaC is of another pull request. The timers of
// both are joined into one plan; with shaC approved the task may close until one comes back.
func TestClosed_JoinedTimersThroughTheClose(t *testing.T) {
	for name, back := range map[string]func(w *pushedWorld){
		"shaA lands on main": func(w *pushedWorld) { w.onMain(shaA, "feat: prices (DEMO-1)") },
		"shaB opened again":  func(w *pushedWorld) { w.record.PRs[0].State = deliverymodel.PROpen },
	} {
		t.Run(name, func(t *testing.T) {
			w, seven := lookedAt(t)
			w.reports(shaA, shaB, shaC)
			w.record.PRs[0].OldHeads, w.offMain = nil, true
			w.record.Commits = []deliverymodel.Commit{{Repo: "acme/shop", SHA: shaA, Start: true}, {Repo: "acme/shop", SHA: shaB, Prev: shaA}}
			w.second(deliverymodel.PROpen, shaC)
			w.close(7)
			first := PlanInput{TenantID: "alice", Person: "alice", Head: seven}
			last := PlanInput{TenantID: "alice", Person: "alice", Head: &Head{Repo: "acme/shop", SHA: shaC, Quiet: true, PR: 8}}
			require.NoError(t, w.plan(t.Context(), last.withEarlier(&first)))
			require.Equal(t, []string{shaC}, w.planned())
			require.Empty(t, w.held())

			back(w)

			assert.Contains(t, w.held(), "and commit ")
		})
	}
}
