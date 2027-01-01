package refresh_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/utc"
)

func ended(name, conclusion string) model.Check { return passed(name, conclusion) }

// allNeeded is busy with the check that stands for all tests required too.
func allNeeded(t *testing.T) (records, *queue) {
	r, q := busy(t)
	s := newSite(t, r)
	s.lines.EXPECT().SetChecks(owner(), project, []string{"tests", "every-test"}, "").Return(nil).Once()
	_, err := s.svc.SetChecks(owner(), project, []string{"tests", "every-test"})
	require.NoError(t, err)
	r.line.Checks = []string{"tests", "every-test"}
	return r, q
}

// partly has the push of commit a tested, with most results from the cache.
func partly(t *testing.T) (records, *queue) {
	r, q := allNeeded(t)
	q.push("a", "feat: export (DEMO-1)")
	for i := range q.runs {
		q.runs[i].Status, q.runs[i].Conclusion = "completed", "success"
	}
	q.main.checks[sha("a")] = []model.Check{ended("tests", "success"), ended("every-test", "skipped")}
	return r, q
}

func allGreen() []model.Check {
	return []model.Check{ended("tests", "success"), ended("every-test", "skipped"), ended("every-test", "success")}
}

// The run of a push took most results from the cache: a reviewed commit gets one run of
// every test before it may ship, and none when the nightly run was at the same commit.
func TestTests_AfterAPartTheCandidateGetsAllTests(t *testing.T) {
	r, q := allNeeded(t)
	q.push("a", "feat: export (DEMO-1)")
	says(&r, ok("DEMO-1", "a"))
	q.runs[0].Status, q.runs[0].Conclusion = "completed", "success"
	q.runs[1].Status = "in_progress" // its linter
	q.main.checks[sha("a")] = []model.Check{ended("tests", "success"), ended("every-test", "skipped")}
	q.runs = append(q.runs, release.TestRun{SHA: sha("a"), Ref: "main", Nightly: true, Status: "in_progress"})
	got, _ := q.read(t, &r, kept{})
	assert.Empty(t, got, "a part of the tests is not enough")
	assert.Empty(t, q.begun, "the nightly run at a may still do them")
	q.runs[2].Status, q.runs[2].Conclusion = "completed", "cancelled"
	got, saved := q.read(t, &r, kept{})
	assert.Empty(t, got)
	assert.Equal(t, []string{"main-tests.yml a"}, q.begun)
	require.Len(t, saved, 1)
	start := saved[0]

	got, _ = q.read(t, &r, startsOf(longAgo(start), &start, start))
	assert.Empty(t, got)
	assert.Len(t, q.begun, 1, "one full run")

	q.end("success")
	q.main.checks[sha("a")] = allGreen()
	line, saved := acting{kept: startsOf(longAgo(start), &start, start), tagger: tagger(t, "a", false, nil), tester: q.github()}.run(t, r, q.main)
	r.line = line
	offers(t, r, "a")
	require.Len(t, saved, 1)

	q.push("b", "feat: export more (DEMO-1)")
	says(&r, ok("DEMO-1", "b"))
	q.main.checks[sha("b")] = allGreen()
	got, _ = q.read(t, &r, startsOf(longAgo(start), nil, start))
	assert.Equal(t, "b", got, "the nightly run was at b")
	assert.Len(t, q.begun, 1)
}

// A run by hand of a few tests leaves the check out too; what decides is whether the
// checks were read after it ended.
func TestTests_AfterAFilteredRunByHand(t *testing.T) {
	r, q := partly(t)
	q.runs = append(q.runs, release.TestRun{SHA: sha("a"), Ref: "main", Dispatched: true, Status: "completed", Conclusion: "success", EndedAt: utc.Now().Add(-time.Minute)})
	says(&r, ok("DEMO-1", "a"))
	got, saved := q.read(t, &r, kept{})
	assert.Empty(t, got)
	assert.Equal(t, []string{"main-tests.yml a"}, q.begun)
	require.Len(t, saved, 1)
	q.end("success")
	q.main.checks[sha("a")] = allGreen()
	got, _ = q.read(t, &r, startsOf(longAgo(saved[0]), &saved[0], saved[0]))
	assert.Equal(t, "a", got)
	assert.Len(t, q.begun, 1)
}

// GitHub lists the nightly run as passed before its check was read.
func TestTests_TheNightlyRunJustEnded(t *testing.T) {
	r, q := partly(t)
	q.runs = append(q.runs, release.TestRun{SHA: sha("a"), Ref: "main", Nightly: true, Status: "completed", Conclusion: "success", EndedAt: utc.Now().Add(time.Minute)})
	says(&r, ok("DEMO-1", "a"))
	got, _ := q.read(t, &r, kept{})
	assert.Empty(t, got)
	assert.Empty(t, q.begun, "its check is on the way")
	q.main.checks[sha("a")] = append(q.main.checks[sha("a")], ended("every-test", "success"))
	got, _ = q.read(t, &r, kept{})
	assert.Equal(t, "a", got)
	assert.Empty(t, q.begun)
}

// The nightly run passed at a commit that has long not been the head, and GitHub does not
// answer when its checks are asked for again: what is stored is from before that run.
func TestTests_TheChecksOfAnOlderCommitAreNotRead(t *testing.T) {
	r, q := partly(t)
	for i := range model.MaxChecked {
		q.main.addSHA(fmt.Sprintf("%040x", i+1), "feat: import (DEMO-2)")
	}
	q.read(t, &r, kept{})
	// edit changes the prepared line and its commit a.
	edit := func(change func(*model.Line, *model.Commit)) {
		change(r.line.Line, &r.line.Commits[r.line.Find(sha("a"))])
	}
	edit(func(l *model.Line, c *model.Commit) {
		l.ChecksAddedAt, c.ChecksAt = utc.Now().Add(-2*time.Hour), utc.Now().Add(-time.Hour)
	})
	q.runs = append(q.runs, release.TestRun{SHA: sha("a"), Ref: "main", Nightly: true, Status: "completed", Conclusion: "success", EndedAt: utc.Now().Add(-30 * time.Minute)})
	q.main.checks[sha("a")] = append(q.main.checks[sha("a")], ended("every-test", "success"))
	says(&r, ok("DEMO-1", "a"))
	q.main.silent, q.main.checked = sha("a"), nil
	got, _ := q.read(t, &r, kept{})
	assert.Empty(t, got)
	require.Contains(t, q.main.checked, sha("a"))
	assert.Empty(t, q.begun, "the check of the nightly run may be there")

	q.main.silent = ""
	edit(func(_ *model.Line, c *model.Commit) { c.ChecksTried = utc.Now().Add(-time.Hour) })
	got, _ = q.read(t, &r, kept{})
	assert.Equal(t, "a", got)
	assert.Empty(t, q.begun)
}

// Nothing runs on main at a merge. With the check that stands for all tests required there,
// its commit gets one full run and ships after it. Asked for at the pull request, where it
// never runs, it starts nothing, and only a night that was green there lets the commit ship.
func TestTests_AMergeBetweenTwoNights(t *testing.T) {
	for source, begun := range map[string][]string{model.ChecksFromMain: {"main-tests.yml 1"}, model.ChecksFromPull: nil} {
		t.Run(source, func(t *testing.T) {
			r, gh := pullStep()
			r.line.Checks, r.line.ChecksFrom = []string{"every-test"}, source
			q := &queue{t: t, main: gh}
			pr := pull(1, "hero/DEMO-1", "a")
			squash(&r, gh, 1, &pr, "1", "feat: one (DEMO-1) (#1)")
			r.delivery = []deliverymodel.Delivery{r.delivery[0]}
			gh.checks[sha("1")], gh.checks[sha("a")] = nil, []model.Check{ended("build", "success")}
			says(&r, ok("DEMO-1", "a"))
			got, saved := q.read(t, &r, kept{})
			assert.Empty(t, got)
			var k kept
			if len(saved) > 0 {
				k = startsOf(longAgo(saved[0]), &saved[0], saved[0])
			}
			got, _ = q.read(t, &r, k)
			assert.Empty(t, got, "it waits for that run")
			assert.Equal(t, begun, q.begun)
			if begun != nil {
				q.end("success")
			}
			gh.checks[sha("1")] = []model.Check{ended("every-test", "success")} // of that run, or of a night
			got, _ = q.read(t, &r, k)
			assert.Equal(t, "1", got)
			assert.Equal(t, begun, q.begun)
		})
	}
}
