package refresh_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
)

// pullStep is production at "0", DEMO-1 and DEMO-2 with their records and main.
func pullStep() (records, *mainBranch) {
	r := records{line: stored{lineAt("0")}, tasks: demoTasks()}
	r.delivery = []deliverymodel.Delivery{recordOf("DEMO-1"), recordOf("DEMO-2")}
	return r, newBranch()
}

// squash puts the squash commit of a pull request on main and records it for DEMO-n.
func squash(r *records, gh *mainBranch, n int, pr *deliverymodel.PR, commit, title string) {
	gh.add(commit, title)
	pr.State, pr.MergeSHA = deliverymodel.PRMerged, sha(commit)
	r.delivery[n-1].MergePR(pr)
}

func setPR(r *records, pr deliverymodel.PR) { r.delivery[0].SetPR(&pr) }

func says(r *records, verdicts ...*taskmodel.Comment) { r.verdicts = append(r.verdicts, verdicts...) }

func TestRelease_AFollowUpThatIsSentBackHoldsNothing(t *testing.T) {
	r, gh := pullStep()
	first := pull(1, "hero/DEMO-1", "a")
	squash(&r, gh, 1, &first, "1", "feat: one (DEMO-1) (#1)")
	says(&r, ok("DEMO-1", "a"))
	got, _ := reread(t, &r, gh)
	require.Equal(t, "1", got)

	setPR(&r, pull(2, "hero/DEMO-1", "b"))
	says(&r, back("DEMO-1", "b"))
	a := offers(t, r, "1")
	assert.Nil(t, a.Blocked)

	// The fix replaces the refused head with a forced push.
	setPR(&r, pull(2, "hero/DEMO-1", "c"))
	offers(t, r, "1") // the refused commit is still one of an open pull request

	// Merged without an ok of the new head it is held, and accepted by one.
	second := pull(2, "hero/DEMO-1", "c")
	squash(&r, gh, 1, &second, "2", "fix: two (DEMO-1) (#2)")
	got, a = reread(t, &r, gh)
	assert.Empty(t, got)
	assert.Equal(t, release.ReasonBack, a.Blocked.Reason)
	says(&r, ok("DEMO-1", "c"))
	offers(t, r, "2")
}

// The push of the direct commit was lost, so the record of the task has only the
// pull request.
func TestRelease_ABackOnAPullRequestOfATaskWhosePushWasLost(t *testing.T) {
	r, gh := pullStep()
	gh.add("1", "feat: one (DEMO-1)")
	says(&r, ok("DEMO-1", "1"))
	got, _ := reread(t, &r, gh)
	require.Equal(t, "1", got)

	setPR(&r, pull(2, "hero/DEMO-1", "b"))
	says(&r, back("DEMO-1", "b"))
	assert.Nil(t, offers(t, r, "1").Blocked)

	// 1200 more pushes, the refused head is long gone.
	for i := range 1200 {
		pr := pull(2, "hero/DEMO-1", "c")
		pr.HeadSHA = fmt.Sprintf("%040x", i)
		setPR(&r, pr)
	}
	offers(t, r, "1")

	pr := pull(2, "hero/DEMO-1", "c")
	squash(&r, gh, 1, &pr, "2", "fix: two (DEMO-1) (#2)")
	got, a := reread(t, &r, gh)
	assert.Empty(t, got, "merged, the refusal is about main")
	assert.Equal(t, release.ReasonBack, a.Blocked.Reason)
}

func TestRelease_AMergedFixClearsTheRefusedCommit(t *testing.T) {
	r, gh := pullStep()
	gh.add("1", "feat: one (DEMO-1)")
	r.delivery[0].AddCommit(&deliverymodel.Commit{Repo: "acme/app", SHA: sha("1"), OnDefault: true})
	says(&r, back("DEMO-1", "1"))
	_, a := reread(t, &r, gh)
	require.Equal(t, release.ReasonBack, a.Blocked.Reason)
	pr := pull(2, "hero/DEMO-1", "b")
	squash(&r, gh, 1, &pr, "2", "fix: one (DEMO-1) (#2)")
	says(&r, ok("DEMO-1", "b"))
	got, a := reread(t, &r, gh)
	assert.Equal(t, "2", got)
	assert.Nil(t, a.Blocked)
}

func TestRelease_ARevertClearsTheRefusedCommit(t *testing.T) {
	r, gh := pullStep()
	first := pull(1, "hero/DEMO-1", "a")
	squash(&r, gh, 1, &first, "1", "feat: one (DEMO-1) (#1)")
	says(&r, ok("DEMO-1", "a"), back("DEMO-1", "1"))
	_, a := reread(t, &r, gh)
	require.Equal(t, release.ReasonBack, a.Blocked.Reason)

	revert := pull(2, "revert-1-hero/DEMO-1", "b")
	squash(&r, gh, 1, &revert, "2", `Revert "feat: one (DEMO-1) (#1)" (#2)`)
	got, _ := reread(t, &r, gh)
	assert.Empty(t, got, "a revert is read like any other work")
	says(&r, ok("DEMO-1", "b"))
	a = offers(t, r, "2")
	assert.Nil(t, a.Blocked)
}

func TestRelease_ASecondKeyInTheTitleNeedsNoOk(t *testing.T) {
	r, gh := pullStep()
	pr := pull(1, "hero/DEMO-1", "a")
	squash(&r, gh, 1, &pr, "1", "fix: what DEMO-2 broke (DEMO-1) (#1)")
	r.delivery[1].MergePR(&pr) // its key is in the title
	says(&r, ok("DEMO-1", "a"))
	got, a := reread(t, &r, gh)
	assert.Equal(t, "1", got)
	assert.Nil(t, a.Blocked)
}

// Each may ship as soon as it is merged. The push can be read before the merge is
// recorded: then nobody knows yet what the ok is about, and the merge event has
// main read again.
func TestRelease_TwoPullRequestsMergedInARow(t *testing.T) {
	r, gh := pullStep()
	says(&r, ok("DEMO-1", "a"), ok("DEMO-2", "b"))
	gh.add("1", "feat: one (DEMO-1) (#1)")
	got, a := reread(t, &r, gh)
	assert.Empty(t, got)
	assert.Equal(t, release.ReasonNoReview, a.Blocked.Reason)

	first := merged(1, "a", "1")
	r.delivery[0].MergePR(&first)
	s := newSite(t, r)
	s.all.EXPECT().AddHead(mock.Anything, "acme/app", sha("1")).Return(true, nil).Once()
	s.svc.Merged(alice(), "Acme/App", sha("1"))
	assert.Equal(t, []string{"acme/app"}, s.started)
	got, _ = reread(t, &r, gh)
	assert.Equal(t, "1", got)

	second := pull(2, "hero/DEMO-2", "b")
	squash(&r, gh, 2, &second, "2", "feat: two (DEMO-2) (#2)")
	delete(gh.checks, sha("2")) // its tests still run
	got, a = reread(t, &r, gh)
	assert.Equal(t, "1", got)
	assert.Nil(t, a.Blocked)
	gh.checks[sha("2")] = gh.checks[sha("1")]
	got, _ = reread(t, &r, gh)
	assert.Equal(t, "2", got)
}

// The record can miss a merge, or not know yet what a merged pull request took in:
// a "back" then holds, for the refused work may be on main.
func TestRelease_ABackOnAPullRequestThatMayBeOnMain(t *testing.T) {
	r, gh := pullStep()
	gh.add("1", "feat: one (DEMO-1) (#1)")
	r.delivery[0].AddCommit(&deliverymodel.Commit{Repo: "acme/app", SHA: sha("1"), OnDefault: true})
	setPR(&r, pull(1, "hero/DEMO-1", "a"))
	says(&r, ok("DEMO-1", "1"), back("DEMO-1", "a"))
	got, a := reread(t, &r, gh)
	assert.Empty(t, got)
	require.NotNil(t, a.Blocked)
	assert.Equal(t, release.ReasonBack, a.Blocked.Reason)
}

func TestRelease_ABackOnAClosedPullRequest(t *testing.T) {
	r, gh := pullStep()
	closed := pull(1, "fix", "a")
	closed.State = deliverymodel.PRClosed
	setPR(&r, closed)
	pr := pull(2, "hero/DEMO-1", "b")
	squash(&r, gh, 1, &pr, "1", "feat: one (DEMO-1) (#2)")
	says(&r, ok("DEMO-1", "b"), back("DEMO-1", "a"))
	_, a := reread(t, &r, gh)
	require.NotNil(t, a.Blocked, "its commits may be in the other one")
	r.delivery[0].FindPR("acme/app", 2).Commits = []string{sha("b")}
	offers(t, r, "1")
}
