package release

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A pull request of DEMO-C whose title also names DEMO-B: an old back of DEMO-B at
// a commit the branch took in does not hold the merge, since DEMO-B's own work was
// accepted later on a commit that is not on this branch.
func TestJudge_TaskNamedOnlyInTheTitleDoesNotHoldTheMerge(t *testing.T) {
	f := facts(line("c"),
		Verdict{TaskKey: "DEMO-C", SHA: sha("h"), OK: true, At: at(3)},
		Verdict{TaskKey: "DEMO-B", SHA: sha("x"), OK: false, At: at(1)},
		Verdict{TaskKey: "DEMO-B", SHA: sha("y"), OK: true, At: at(2)},
	)
	f.Merges = []Merge{
		{TaskKey: "DEMO-C", SHA: sha("c"), Head: sha("h"), Commits: []string{sha("x")}, Own: true},
		{TaskKey: "DEMO-B", SHA: sha("c"), Head: sha("h"), Commits: []string{sha("x")}},
	}
	want(t, Judge(f), "c", "", "")
}

// The same back holds the merge when the pull request is DEMO-B's own branch.
func TestJudge_BackOfTheBranchTaskStillHoldsTheMerge(t *testing.T) {
	l := line("c")
	l.Commits[0].Keys = []string{"DEMO-B"}
	f := facts(l, Verdict{TaskKey: "DEMO-B", SHA: sha("h"), OK: false, At: at(3)})
	f.Merges = []Merge{{TaskKey: "DEMO-B", SHA: sha("c"), Head: sha("h"), Own: true}}
	want(t, Judge(f), "", "c", ReasonBack)
}

// Only an ok that accepts DEMO-B's work answers its back: one that speaks for a
// single commit, or names none, leaves the merge held.
func TestJudge_OnlyAnOkOfTheWorkAnswersTheBack(t *testing.T) {
	for name, later := range map[string]Verdict{
		"commit only": {TaskKey: "DEMO-B", SHA: sha("z"), OK: true, CommitOnly: true, At: at(2)},
		"no commit":   {TaskKey: "DEMO-B", OK: true, At: at(2)},
	} {
		f := facts(line("c"),
			Verdict{TaskKey: "DEMO-C", SHA: sha("h"), OK: true, At: at(3)},
			Verdict{TaskKey: "DEMO-B", SHA: sha("x"), OK: false, At: at(1)},
			later,
		)
		f.Merges = []Merge{
			{TaskKey: "DEMO-C", SHA: sha("c"), Head: sha("h"), Commits: []string{sha("x")}, Own: true},
			{TaskKey: "DEMO-B", SHA: sha("c"), Head: sha("h"), Commits: []string{sha("x")}},
		}
		a := Judge(f)
		if !assert.NotNil(t, a.Blocked, name) {
			continue
		}
		assert.Equal(t, ReasonBack, a.Blocked.Reason, name)
	}
}
