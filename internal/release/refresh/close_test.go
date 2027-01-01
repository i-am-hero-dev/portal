package refresh_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

func inReview() *taskmodel.Task {
	tk := task("DEMO-1")
	tk.Status = taskmodel.StatusReview
	return tk
}

func refused(t *testing.T, r records, why string) {
	t.Helper()
	err := newSite(t, r).svc.MayClose(alice(), inReview())
	require.Error(t, err)
	assert.Equal(t, 409, errx.HTTPStatus(err))
	assert.Contains(t, err.Error(), why)
}

func closes(t *testing.T, r records) {
	t.Helper()
	require.NoError(t, newSite(t, r).svc.MayClose(alice(), inReview()))
}

// after is the verdict or report that was stored that long after the start.
func after(c *taskmodel.Comment, seconds int) *taskmodel.Comment {
	c.CreatedAt = utc.Now().Add(time.Duration(seconds-3600) * time.Second)
	return c
}

func recordWith(commits ...string) *deliverymodel.Delivery {
	d := recordOf("DEMO-1")
	for i, l := range commits {
		d.Commits = append(d.Commits, deliverymodel.Commit{Repo: "acme/app", SHA: sha(l), At: utc.Now().Add(time.Duration(i) * time.Minute)})
	}
	return &d
}

// The closing rule reads the task's stored commits, hand-over and verdicts. Which report
// is the hand-over, and what a merge or a deletion leaves out, the task storage decides.
func TestMayClose_FromStoredFacts(t *testing.T) {
	r := records{}
	refused(t, r, "nobody reviewed it")
	r.handOver = after(handOver("DEMO-1", time.Time{}, "a"), 1)
	says(&r, after(ok("DEMO-1", "a"), 2))
	closes(t, r) // GitHub told nothing: the hand-over names the commit

	r.handOver = after(handOver("DEMO-1", time.Time{}, "b"), 3)
	refused(t, r, "no ok review since the last hand-over")

	r.record = recordWith("a", "b")
	refused(t, r, "bbbbbbbb has no ok review")
	says(&r, after(ok("DEMO-1", "b"), 4))
	closes(t, r)

	r.handOver = after(handOver("DEMO-1", time.Time{}, "c"), 5)
	says(&r, after(ok("DEMO-1", "b"), 6))
	refused(t, r, "no ok review since the last hand-over")
	says(&r, after(ok("DEMO-1", "c"), 7))
	closes(t, r)
}

// The fix of a back went to the second repo of the project and got its ok there: the
// task closes and the commit may ship. Newer work in the first repo needs its own ok.
func TestMayClose_AnOkInTheSecondRepo(t *testing.T) {
	linked := func(repo, letter string) taskmodel.CommitRef {
		return taskmodel.CommitRef{SHA: sha(letter), URL: "https://github.com/" + repo + "/commit/" + sha(letter)}
	}
	r, gh := released()
	report := func(seconds int, refs ...taskmodel.CommitRef) {
		c := after(handOver("DEMO-1", time.Time{}), seconds)
		c.Report.Commits = refs
		r.handOver, r.handed = c, append(r.handed, c)
	}
	gh.add("a", "feat: one (DEMO-1)")
	r.record = recordWith("a")
	r.delivery = []deliverymodel.Delivery{*r.record}
	report(1, taskmodel.CommitRef{SHA: sha("a")})
	refusal := after(back("DEMO-1", "a"), 2)
	refusal.Review.Points = []taskmodel.ReviewPoint{{Likelihood: "now", Severity: taskmodel.SeverityShould, What: "x"}}
	says(&r, refusal)
	report(3, linked("acme/lib", "c"))
	refused(t, r, "sent it back")
	got, a := reread(t, &r, gh)
	assert.Empty(t, got)
	assert.Equal(t, release.ReasonBack, a.Blocked.Reason)

	says(&r, after(ok("DEMO-1", "c"), 4))
	closes(t, r)
	assert.Nil(t, offers(t, r, "a").Blocked)

	// The accepted commit listed again beside new work does not accept that work.
	report(5, linked("acme/lib", "c"), linked("acme/lib", "d"))
	says(&r, after(ok("DEMO-1", "c"), 6))
	refused(t, r, "aaaaaaaa has no ok review")
	offers(t, r, "")
	says(&r, after(ok("DEMO-1", "d"), 7))
	closes(t, r)

	// A repo that is not the project's answers nothing.
	report(8, linked("mallory/lib", "e"))
	says(&r, after(ok("DEMO-1", "e"), 9))
	refused(t, r, "aaaaaaaa has no ok review")
	offers(t, r, "")

	r.record = recordWith("a", "b")
	r.delivery = []deliverymodel.Delivery{*r.record}
	refused(t, r, "bbbbbbbb has no ok review")
	gh.add("b", "fix: more of one (DEMO-1)")
	got, a = reread(t, &r, gh)
	assert.Empty(t, got)
	assert.Equal(t, sha("a"), a.Blocked.Commit.SHA, "it may lack what the newer commit fixes")
}

// The commit has no ok on its task; the task whose pull request carried it has one.
func TestMayClose_AnOkOfTheTaskThatCarriedTheCommit(t *testing.T) {
	r := records{}
	r.record = recordWith("a")
	r.handOver = after(handOver("DEMO-1", time.Time{}, "a"), 1)
	says(&r, after(ok("DEMO-1", "f"), 2))
	refused(t, r, "aaaaaaaa has no ok review")

	other := recordOf("DEMO-2")
	r.delivery = []deliverymodel.Delivery{other}
	r.followUps = []*taskmodel.Comment{after(ok("DEMO-2", "a"), 3)}
	closes(t, r)
}
