package refresh_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/utc"
)

func ran(id int64, conclusion string) []model.Check {
	return []model.Check{{ID: id, Name: "tests", Status: "completed", Conclusion: conclusion}}
}

// from has the project take its checks from there: the write, and the line after it.
func from(t *testing.T, r *records, source string) {
	t.Helper()
	s := newSite(t, *r)
	s.lines.EXPECT().SetChecks(mock.Anything, project, []string{"tests"}, source).Return(nil).Once()
	_, err := s.svc.SetChecksFrom(alice(), project, []string{"tests"}, source)
	require.NoError(t, err)
	assert.Equal(t, []string{"acme/app"}, s.started)
	if source != "" {
		r.line.ChecksFrom = source
	}
}

// squashedA is DEMO-1 whose pull request 1 with head a became the commit 1.
func squashedA(t *testing.T, source string) (records, *mainBranch) {
	t.Helper()
	r, gh := pullStep()
	r.line.ChecksFrom = source
	pr := pull(1, "hero/DEMO-1", "a")
	squash(&r, gh, 1, &pr, "1", "feat: one (DEMO-1) (#1)")
	return r, gh
}

// No check runs on main: what the pull request passed makes its commit the candidate.
func TestRelease_TheChecksOfThePullRequest(t *testing.T) {
	r, gh := squashedA(t, model.ChecksFromPull)
	gh.checks[sha("1")], gh.checks[sha("a")] = nil, ran(1, "success")
	says(&r, ok("DEMO-1", "a"))
	got, _ := reread(t, &r, gh)
	assert.Equal(t, "1", got)

	gh.add("2", "fix: two (DEMO-1)") // pushed straight to main
	gh.checks[sha("2")] = nil
	says(&r, ok("DEMO-1", "2"))
	got, a := reread(t, &r, gh)
	assert.Equal(t, "1", got)
	assert.Equal(t, sha("2"), a.Checks.Commit.SHA)
}

func TestRelease_ThePushIsReadBeforeTheMerge(t *testing.T) {
	r, gh := pullStep()
	r.line.ChecksFrom = model.ChecksFromPull
	gh.add("1", "feat: one (DEMO-1) (#1)")
	gh.checks[sha("1")], gh.checks[sha("a")] = nil, ran(1, "success")
	says(&r, ok("DEMO-1", "a"))
	got, _ := reread(t, &r, gh)
	assert.Empty(t, got)

	pr := merged(1, "a", "1")
	r.delivery[0].MergePR(&pr)
	s := newSite(t, r)
	assert.Nil(t, s.state().Answer.Candidate, "its checks are not read yet")
	s.all.EXPECT().AddHead(mock.Anything, "acme/app", sha("1")).Return(true, nil).Once()
	s.svc.Merged(context.Background(), "acme/app", sha("1"))
	assert.NotEmpty(t, s.started)
	got, _ = reread(t, &r, gh)
	assert.Equal(t, "1", got)
}

func TestRelease_TheSourceChanges(t *testing.T) {
	r, gh := squashedA(t, "")
	says(&r, ok("DEMO-1", "a"))
	got, _ := reread(t, &r, gh) // green on main
	require.Equal(t, "1", got)

	from(t, &r, model.ChecksFromPull)
	got, _ = reread(t, &r, gh)
	assert.Equal(t, "1", got, "green on main counts all the same")
	gh.checks[sha("1")] = nil
	got, _ = reread(t, &r, gh)
	assert.Empty(t, got, "nothing ran at the pull request")
	gh.checks[sha("a")], gh.checks[sha("1")] = ran(1, "success"), nil
	got, _ = reread(t, &r, gh)
	assert.Equal(t, "1", got)

	from(t, &r, "") // names alone keep the source
	assert.NotNil(t, newSite(t, r).state().Answer.Candidate)
	from(t, &r, model.ChecksFromMain)
	assert.Nil(t, newSite(t, r).state().Answer.Candidate, "what was read is of the pull request")
	_, err := newSite(t, r).svc.SetChecksFrom(alice(), project, []string{"tests"}, "somewhere")
	assert.Error(t, err)
}

func TestRelease_ACheckRunAgainAfterTheMerge(t *testing.T) {
	r, gh := squashedA(t, model.ChecksFromPull)
	gh.checks[sha("a")], gh.checks[sha("1")] = ran(1, "failure"), nil
	says(&r, ok("DEMO-1", "a"))
	got, _ := reread(t, &r, gh)
	require.Empty(t, got)

	gh.checks[sha("a")] = append(ran(2, "success"), ran(1, "failure")...)
	s := newSite(t, r)
	s.all.EXPECT().CheckFinished(mock.Anything, "acme/app", sha("a"), "tests").Return(true, nil).Once()
	s.svc.Checked(context.Background(), "acme/app", sha("a"), "tests")
	assert.NotEmpty(t, s.started, "the branch is read again")
	r.line.CheckNotes = []model.CheckNote{{SHA: sha("a"), At: utc.Now()}} // what the storage notes
	assert.Contains(t, newSite(t, r).state().Answer.Checks.Detail, "finished again")
	got, _ = reread(t, &r, gh)
	assert.Equal(t, "1", got)
}

// The check fails while its commit is being merged and read: nobody has stored yet whose
// checks count for the new commit.
func TestRelease_ACheckThatEndsDuringTheFirstRead(t *testing.T) {
	r, gh := squashedA(t, model.ChecksFromPull)
	gh.checks[sha("a")], gh.checks[sha("1")] = ran(1, "success"), nil
	says(&r, ok("DEMO-1", "a"))
	r.line.Heads = gh.pushed
	gh.pushed = nil
	s, saved := readStep(t, r, gh)
	var note model.CheckNote
	gh.asks = func(commit string) {
		if commit != sha("a") {
			return
		}
		note = model.CheckNote{SHA: commit, At: utc.Now()}
		s.all.EXPECT().CheckFinished(mock.Anything, "acme/app", commit, "tests").Return(true, nil).Once()
		s.svc.Checked(context.Background(), "acme/app", commit, "tests")
		assert.NotEmpty(t, s.started, "read once more")
	}
	require.NoError(t, s.activity(gh.github(t), demoProjects(t)).Read(context.Background(), "acme/app"))
	r.line = stored{saved()}
	r.line.CheckNotes = []model.CheckNote{note}
	offers(t, r, "") // what was read may be old
	gh.asks = nil
	got, _ := reread(t, &r, gh)
	assert.Equal(t, "1", got)
}

// One pushed straight to main without checks lies below a pull request that is green on
// main. That clears both, also once the pull request is green too.
func TestRelease_GreenOnMainAndAtThePullRequest(t *testing.T) {
	for name, before := range map[string][]model.Check{"both from the start": ran(1, "success"), "the pull request was red first": ran(1, "failure")} {
		t.Run(name, func(t *testing.T) {
			r, gh := pullStep()
			r.line.ChecksFrom = model.ChecksFromPull
			gh.add("1", "fix: one (DEMO-1)")
			pr := pull(2, "hero/DEMO-1", "b")
			squash(&r, gh, 1, &pr, "2", "feat: two (DEMO-1) (#2)") // green on main
			gh.checks[sha("1")], gh.checks[sha("b")] = nil, before
			says(&r, ok("DEMO-1", "1"), ok("DEMO-1", "b"))
			got, _ := reread(t, &r, gh)
			assert.Equal(t, "2", got)
			gh.checks[sha("b")] = ran(2, "success")
			got, _ = reread(t, &r, gh)
			assert.Equal(t, "2", got)
			gh.checks[sha("2")] = nil
			got, a := reread(t, &r, gh)
			assert.Empty(t, got, "the pull request alone does not clear what lies below")
			assert.Equal(t, sha("1"), a.Checks.Commit.SHA)
		})
	}
}
