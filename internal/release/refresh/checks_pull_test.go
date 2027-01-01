package refresh

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/utc"
)

func TestNewestRuns(t *testing.T) {
	run := func(id int64, conclusion string) model.Check {
		return model.Check{ID: id, Name: "build", Status: "completed", Conclusion: conclusion}
	}
	other := model.Check{ID: 1, Name: "lint", Status: "completed", Conclusion: "failure"}
	for name, tc := range map[string]struct {
		have []model.Check
		want []model.Check
	}{
		"none":                    {},
		"failed, then green":      {[]model.Check{run(2, "success"), other, run(1, "failure")}, []model.Check{run(2, "success"), other}},
		"green, then failed":      {[]model.Check{run(1, "success"), run(2, "failure")}, []model.Check{run(2, "failure")}},
		"green, then it runs":     {[]model.Check{run(1, "success"), run(2, "")}, []model.Check{run(2, "")}},
		"skipped after green":     {[]model.Check{run(2, "skipped"), run(1, "success")}, []model.Check{run(1, "success")}},
		"skipped before it fails": {[]model.Check{run(2, "failure"), run(1, "skipped")}, []model.Check{run(2, "failure")}},
		"only skipped":            {[]model.Check{run(2, "skipped"), run(1, "skipped")}, []model.Check{run(2, "skipped")}},
	} {
		t.Run(name, func(t *testing.T) { assert.Equal(t, tc.want, newestRuns(tc.have)) })
	}
}

// What is stored of an older commit is kept only while it is of the commit whose
// checks count now.
func TestReadChecks_OlderCommitOfTheOtherSource(t *testing.T) {
	const n = model.MaxChecked + 2
	s, r := &storedLine{}, &checkRuns{at: map[string][]model.Check{"head": testsRan("success")}}
	s.line.Checks = []string{"tests"}
	s.read(t, r, n)
	s.line.ChecksFrom, s.heads = model.ChecksFromPull, map[string]string{commitID(0): "head"}
	got := s.read(t, r, n)
	assert.Equal(t, []string{commitID(0), "head"}, r.asked[model.MaxChecked:])
	assert.Equal(t, "head", got[0].ChecksOf)
	assert.True(t, got[0].ChecksRead)

	s.line.ChecksFrom = model.ChecksFromMain
	got = s.read(t, r, n)
	assert.Equal(t, []string{commitID(0)}, r.asked[model.MaxChecked:])
	assert.Empty(t, got[0].ChecksOf)
}

// outdated are the ways in which the stored checks of commit 0 go out of date.
var outdated = map[string]func(l *model.Line){
	"a note":            func(l *model.Line) { l.CheckNotes = []model.CheckNote{{SHA: commitID(0), At: utc.Now()}} },
	"the cache expired": func(l *model.Line) { l.Commits[0].ChecksAt = utc.Now().Add(-checksKept) },
	"a required check":  func(l *model.Line) { l.ChecksAddedAt = utc.Now() },
	"a lost note":       func(l *model.Line) { l.NotesLostAt = utc.Now() },
}

// greenOnMain has commit 0 stored as green on the branch, older than the newest. Then its
// run there fails, and its pull request is green.
func greenOnMain(t *testing.T, n int) (*storedLine, *checkRuns) {
	t.Helper()
	s, r := &storedLine{heads: map[string]string{commitID(0): "head"}}, &checkRuns{found: testsRan("success")}
	s.line.Checks, s.line.ChecksFrom = []string{"tests"}, model.ChecksFromPull
	got := s.read(t, r, n)
	assert.Empty(t, got[0].ChecksOf)
	assert.True(t, got[0].ChecksRead)
	r.at = map[string][]model.Check{commitID(0): testsRan("failure"), "head": testsRan("success")}
	return s, r
}

// The run on the branch turns red: the same read takes the checks of the pull request.
func TestReadChecks_AnOlderCommitFallsBackToItsPullRequest(t *testing.T) {
	for name, outdate := range outdated {
		t.Run(name, func(t *testing.T) {
			const n = model.MaxChecked + 1
			s, r := greenOnMain(t, n)
			outdate(&s.line)
			got := s.read(t, r, n)
			assert.Equal(t, []string{commitID(0), "head"}, r.asked[model.MaxChecked:])
			assert.Equal(t, "head", got[0].ChecksOf)
			assert.Equal(t, testsRan("success"), got[0].Checks)
			assert.True(t, got[0].ChecksRead)
		})
	}
}

// GitHub does not answer about the pull request: the green run on the branch is over all
// the same, and the next read asks for both again.
func TestReadChecks_TheFallbackIsNotAnswered(t *testing.T) {
	for name, outdate := range outdated {
		t.Run(name, func(t *testing.T) {
			const n = model.MaxChecked + 1
			s, r := greenOnMain(t, n)
			outdate(&s.line)
			r.failAt, r.err = []string{"head"}, errors.New("bad gateway")
			got := s.read(t, r, n)
			assert.False(t, got[0].ChecksRead)
			assert.Empty(t, got[0].Checks)
			assert.WithinDuration(t, utc.Now(), got[0].ChecksTried, time.Minute)

			r.failAt = nil
			got = s.read(t, r, n)
			assert.Equal(t, []string{commitID(0), "head"}, r.asked[model.MaxChecked:])
			assert.Equal(t, "head", got[0].ChecksOf)
			assert.True(t, got[0].ChecksRead)
		})
	}
}

// A commit once green on the branch cannot be read any more. That it was tried is
// remembered, so the others get their turn first.
func TestReadChecks_AFailedReadOfAGreenOneGoesToTheEnd(t *testing.T) {
	const n = model.MaxChecked + 2
	s, r := greenOnMain(t, n)
	s.line.ChecksAddedAt = utc.Now()
	r.failAt, r.err = []string{commitID(0)}, errors.New("bad gateway")
	got := s.read(t, r, n)
	assert.False(t, got[0].ChecksRead)

	s.line.ChecksAddedAt = time.Time{}
	s.line.Commits[1].ChecksAt = utc.Now().Add(-checksKept)
	s.read(t, r, n)
	assert.Equal(t, []string{commitID(1), commitID(0)}, r.asked[model.MaxChecked:])
}
