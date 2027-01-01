package reaction

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// The report names shaA and shaB, both heads of the pull request that closes before the plan.
// What has shaA besides it keeps it.
func TestQuiet_AClosedPullRequestLeavesOtherWork(t *testing.T) {
	for name, c := range map[string]struct {
		besides func(w *pushedWorld)
		want    []string
	}{
		"on main": {func(w *pushedWorld) { w.onMain(shaA, "feat: prices (DEMO-1)") }, []string{shaA}},
		"another repository": {func(w *pushedWorld) {
			w.repos = append(w.repos, "acme/lib")
			w.commits["acme/lib"] = []Commit{{SHA: shaA, At: noon}}
			w.report.Report.Commits[0].URL = "https://github.com/acme/lib/commit/" + shaA
		}, []string{shaA}},
		"another pull request": {func(w *pushedWorld) {
			w.record.PRs = append(w.record.PRs, deliverymodel.PR{Repo: "acme/shop", Number: 8, Branch: "hero/DEMO-1", State: deliverymodel.PROpen, HeadSHA: shaA})
		}, []string{shaA}},
		"closed only": {func(*pushedWorld) {}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			w := inReview(t)
			w.record.Commits = nil // shaA is not on main
			w.report = handOver(taskmodel.CommitRef{SHA: shaA}, taskmodel.CommitRef{SHA: shaB})
			w.report.CreatedAt = noon
			w.now = func() time.Time { return noon.Add(time.Minute) }
			w.head(7, shaB)
			seen := &Head{Repo: "acme/shop", SHA: shaB, Quiet: true, PR: 7, Changes: w.record.PRs[0].HeadChanges}
			w.record.PRs[0].State = deliverymodel.PRClosed
			c.besides(w)
			w.now = func() time.Time { return noon.Add(time.Minute + Grace) }

			require.NoError(t, w.plan(t.Context(), PlanInput{TenantID: "alice", Person: "alice", Head: seen}))

			assert.ElementsMatch(t, c.want, w.planned())
		})
	}
}

// lookedAt is a task that reported shaA at noon, and what the timer of pull request 7 saw
// after a push of shaB one minute later.
func lookedAt(t *testing.T) (*pushedWorld, *Head) {
	w := inReview(t)
	w.now = func() time.Time { return noon.Add(time.Minute) }
	w.head(7, shaB)
	seen := &Head{Repo: "acme/shop", SHA: shaB, Quiet: true, PR: 7, Changes: w.record.PRs[0].HeadChanges}
	w.now = func() time.Time { return noon.Add(time.Minute + Grace) }
	return w, seen
}

// reports has the last report, of noon, name the commits, none of which is on main.
func (w *pushedWorld) reports(shas ...string) {
	w.report.ID = bson.NewObjectID()
	w.record.Commits, w.report.Report.Commits = nil, nil
	for _, sha := range shas {
		w.report.Report.Commits = append(w.report.Report.Commits, taskmodel.CommitRef{SHA: sha})
	}
}

// second adds pull request 8 of the task, with a head that nobody pushed just now.
func (w *pushedWorld) second(state, head string) {
	w.record.PRs = append(w.record.PRs, deliverymodel.PR{Repo: "acme/shop", Number: 8, Branch: "hero/DEMO-1", State: state, HeadSHA: head, At: noon.Add(time.Minute)})
}

func (w *pushedWorld) close(n int) {
	pr := w.record.FindPR("acme/shop", n)
	pr.State, pr.At = deliverymodel.PRClosed, w.now()
}

func (w *pushedWorld) quietPlan(seen *Head) error {
	return w.plan(w.t.Context(), PlanInput{TenantID: "alice", Person: "alice", Head: seen})
}

// shaA and shaB came in one push, so shaA was the head of nothing.
func TestClosed_ACommitThatWasNeverAHead(t *testing.T) {
	for name, told := range map[string]bool{"the record has the push": true, "only GitHub knows": false} {
		t.Run(name, func(t *testing.T) {
			w := inReview(t)
			w.openPR(shaB)
			w.reports(shaA, shaB)
			if told {
				w.record.Commits = []deliverymodel.Commit{{Repo: "acme/shop", SHA: shaA, Start: true}, {Repo: "acme/shop", SHA: shaB, Prev: shaA}}
			}
			w.offMain = true
			w.now = func() time.Time { return noon.Add(time.Minute) }
			w.head(7, shaC)
			seen := &Head{Repo: "acme/shop", SHA: shaC, Quiet: true, PR: 7, Changes: w.record.PRs[0].HeadChanges}
			w.now = func() time.Time { return noon.Add(time.Minute + Grace) }
			w.close(7)

			require.NoError(t, w.quietPlan(seen))

			assert.Empty(t, w.planned())
		})
	}
}

// The timer is from before the permission named its pull request.
func TestClosed_AnOldTimer(t *testing.T) {
	w, _ := lookedAt(t)
	w.reports(shaA, shaB)
	w.close(7)
	require.NoError(t, w.quietPlan(&Head{Repo: "acme/shop", SHA: shaB, Quiet: true}))
	assert.Empty(t, w.planned())
}

// One plan answers the timers of two pull requests, and keeps the head of one.
func TestClosed_TwoTimersOfOnePlan(t *testing.T) {
	for name, c := range map[string]struct {
		closed []int
		want   []string
	}{
		"both closed": {[]int{7, 8}, nil},
		"one closed":  {[]int{7}, []string{shaC}},
	} {
		for _, first := range []int{7, 8} {
			t.Run(name, func(t *testing.T) {
				w, seven := lookedAt(t)
				w.reports(shaB, shaC)
				w.second(deliverymodel.PROpen, shaC)
				in := PlanInput{TenantID: "alice", Person: "alice", Head: seven}
				last := PlanInput{TenantID: "alice", Person: "alice", Head: &Head{Repo: "acme/shop", SHA: shaC, Quiet: true, PR: 8}}
				if first == 8 {
					in, last = last, in
				}
				for _, n := range c.closed {
					w.close(n)
				}
				require.NoError(t, w.plan(t.Context(), last.withEarlier(&in)))
				assert.Equal(t, c.want, w.planned())
			})
		}
	}
}

// The report links shaB to the repository of the closed pull request while another has it on
// main: it is left out all the same, and nothing is asked.
func TestClosed_ALinkedOneIsLeftOut(t *testing.T) {
	w, seen := lookedAt(t)
	w.repos = append(w.repos, "acme/lib")
	w.reports()
	w.report.Report.Commits = []taskmodel.CommitRef{{SHA: shaB, URL: "https://github.com/acme/shop/commit/" + shaB}}
	w.record.Commits = []deliverymodel.Commit{{Repo: "acme/lib", SHA: shaB, OnDefault: true}}
	w.second(deliverymodel.PROpen, shaC)
	w.close(7)
	p := w.planner()
	asked := &askedAbout{Commits: p.Commits}
	p.Commits = asked
	_, err := p.Plan(t.Context(), w.task, "alice", seen, true)
	require.NoError(t, err)
	assert.Equal(t, []string{shaC}, w.planned())
	assert.NotContains(t, asked.about, shaB)
}

// The first digits of the closed shaB may also begin another commit: it is not left out, the
// plan asks for the full id.
func TestClosed_AShortIDIsNeverSkipped(t *testing.T) {
	w, seen := lookedAt(t)
	w.reports(shaB[:7], shaC)
	w.second(deliverymodel.PROpen, shaC)
	w.close(7)

	err := w.quietPlan(seen)

	require.ErrorContains(t, err, "report the full id")
	for _, r := range w.stored {
		assert.Empty(t, r.Skipped)
	}
}

// shaB is closed-only: nothing is asked of GitHub about it, and shaC does not wait.
func TestClosed_NoLookupHoldsUpOtherWork(t *testing.T) {
	for name, err := range map[string]error{"gone": ErrNoCommit, "GitHub is down": errors.New("502")} {
		t.Run(name, func(t *testing.T) {
			w, seen := lookedAt(t)
			w.reports(shaB)
			w.second(deliverymodel.PROpen, shaC)
			w.close(7)
			w.lost = map[string]error{shaB: err}
			asked := &askedAbout{Commits: w.planner().Commits}
			p := w.planner()
			p.Commits = asked
			_, perr := p.Plan(t.Context(), w.task, "alice", seen, true)
			require.NoError(t, perr)
			assert.Equal(t, []string{shaC}, w.planned())
			assert.NotContains(t, asked.about, shaB)
		})
	}
}
