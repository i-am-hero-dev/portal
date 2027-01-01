package release

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release/model"
)

// pullFacts is line(letters) of a project that takes the checks from the pull
// requests: each commit was made by one whose last commit is the capital letter, and
// all are reviewed and green.
func pullFacts(letters string) *Facts {
	f := facts(line(letters))
	f.Line.ChecksFrom = model.ChecksFromPull
	for i := range f.Line.Commits {
		c := &f.Line.Commits[i]
		c.ChecksOf = "head of " + c.Title
		f.Merges = append(f.Merges, Merge{TaskKey: c.Keys[0], SHA: c.SHA, Head: c.ChecksOf, Own: true})
		f.Verdicts = append(f.Verdicts, verdict(c.Title, true, i+1))
	}
	return f
}

// direct makes the commit at i one that was pushed straight to the branch.
func (f *Facts) direct(i int, checks []model.Check) {
	c := &f.Line.Commits[i]
	c.ChecksOf, c.Checks = "", checks
	for k := range f.Merges {
		if f.Merges[k].SHA == c.SHA {
			f.Merges = append(f.Merges[:k:k], f.Merges[k+1:]...)
			return
		}
	}
}

// waits checks the commit whose checks the newest one waits for.
func waits(t *testing.T, a Answer, title, detail string) {
	t.Helper()
	require.NotNil(t, a.Checks)
	assert.Equal(t, title, a.Checks.Commit.Title)
	assert.Equal(t, detail, a.Checks.Detail)
}

func TestJudge_ChecksOfThePullRequest(t *testing.T) {
	f := pullFacts("bcd")
	want(t, Judge(f), "d", "", "")
	f.Line.Commits[2].Checks = nil
	a := Judge(f)
	want(t, a, "c", "", "")
	waits(t, a, "d", "tests did not run on the last commit of its pull request")
}

func TestJudge_ChecksOfTheOtherSource(t *testing.T) {
	f := pullFacts("b")
	f.Line.Commits[0].ChecksOf = ""
	want(t, Judge(f), "b", "", "") // green on the branch itself
	f.Line.Commits[0].Checks = nil
	a := Judge(f)
	want(t, a, "", "", "")
	waits(t, a, "b", "the checks of its pull request are not read from GitHub yet")
	assert.Nil(t, Untested(&State{Line: f.Line, Merges: f.Merges, Answer: a}))

	f = pullFacts("b")
	f.Line.ChecksFrom = model.ChecksFromMain
	a = Judge(f)
	want(t, a, "", "", "")
	waits(t, a, "b", "its own checks are not read from GitHub yet")
}

// The checks of a pull request do not say that what was pushed before it works.
func TestJudge_ADirectCommitNeedsItsOwnChecks(t *testing.T) {
	f := pullFacts("bcde")
	f.direct(1, nil)
	a := Judge(f)
	want(t, a, "b", "", "")
	waits(t, a, "c", "tests did not run")
	st := Standings(f, &a)[2]
	assert.True(t, st.Green, "its own are")
	assert.Equal(t, "c", st.Unchecked.Title)

	f.Line.Commits[1].TextOnly = true
	want(t, Judge(f), "e", "", "")
	f.Line.Commits[1].TextOnly = false

	f.Line.Heads = []string{sha("b"), sha("d"), sha("e")} // its push was lost
	want(t, Judge(f), "b", "", "")

	f = pullFacts("bcde")
	f.Line.Commits[0].Checks = nil // a green run on the branch at c saw b too
	want(t, Judge(f), "", "", "")
	f.direct(1, green())
	want(t, Judge(f), "e", "", "")
}

func TestJudge_TwoHeadsOfOneCommit(t *testing.T) {
	f := pullFacts("b")
	f.Merges = append(f.Merges, Merge{TaskKey: "DEMO-9", SHA: sha("b"), Head: "another"}, f.Merges[0])
	a := Judge(f)
	want(t, a, "", "", "")
	waits(t, a, "b", "its own checks are not read from GitHub yet")
}

func TestUntested_NotForAPullRequest(t *testing.T) {
	f := pullFacts("b")
	f.Line.Checks, f.Line.Commits[0].Checks = f.Checks, nil
	st := &State{Line: f.Line, Merges: f.Merges, Answer: Judge(f)}
	assert.Nil(t, Untested(st))
	f.direct(0, nil)
	st.Merges, st.Answer = f.Merges, Judge(f)
	assert.NotNil(t, Untested(st))
}

// A pull request that was merged with red checks is cleared by a green run at its commit.
func TestJudge_AGreenRunOnTheBranchClearsAPullRequest(t *testing.T) {
	f := pullFacts("bcd")
	f.Line.Commits[0].Checks, f.Line.Commits[1].Checks = nil, nil
	want(t, Judge(f), "", "", "")
	f.Line.Commits[1].ChecksOf, f.Line.Commits[1].Checks = "", green()
	want(t, Judge(f), "d", "", "")
}
