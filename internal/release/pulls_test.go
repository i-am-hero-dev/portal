package release

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/release/model"
)

const (
	firstHead  = "1111111111111111111111111111111111111111"
	secondHead = "2222222222222222222222222222222222222222"
)

// ofB is a verdict of DEMO-B, the task of commit b.
func ofB(sha string, ok bool, minute int) Verdict {
	return Verdict{TaskKey: "DEMO-B", SHA: sha, OK: ok, At: at(minute)}
}

func TestJudge_ABackOnAnUnmergedPullRequest(t *testing.T) {
	open := []Unmerged{{TaskKey: "DEMO-B", Commits: []string{firstHead, secondHead}}}
	for name, tc := range map[string]struct {
		back      Verdict
		unmerged  []Unmerged
		merges    []Merge
		candidate string
	}{
		"its head":                 {ofB(secondHead, false, 3), open, nil, "c"},
		"an earlier head, short":   {ofB(firstHead[:8], false, 3), open, nil, "c"},
		"no pull request known":    {ofB(secondHead, false, 3), nil, nil, ""},
		"of another task":          {ofB(secondHead, false, 3), []Unmerged{{TaskKey: "DEMO-C", Commits: []string{secondHead}}}, nil, ""},
		"another commit":           {ofB(sha("9"), false, 3), open, nil, ""},
		"a commit on main":         {ofB(sha("b"), false, 3), open, nil, ""},
		"also in a merged request": {ofB(firstHead, false, 3), open, []Merge{{TaskKey: "DEMO-B", SHA: sha("b"), Head: sha("8"), Commits: []string{firstHead}}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := facts(line("bc"), verdict("b", true, 1), verdict("c", true, 1), tc.back)
			f.Unmerged, f.Merges = tc.unmerged, tc.merges
			blocked, why := "", Reason("")
			if tc.candidate == "" {
				blocked, why = "b", ReasonBack
			}
			want(t, Judge(f), tc.candidate, blocked, why)
		})
	}
}

// An ok of work that is not merged accepts nothing on main.
func TestJudge_AnOkOnAnUnmergedPullRequest(t *testing.T) {
	f := facts(line("b"), verdict("b", false, 1), ofB(secondHead, true, 2))
	f.Unmerged = []Unmerged{{TaskKey: "DEMO-B", Commits: []string{secondHead}}}
	want(t, Judge(f), "", "b", ReasonBack)
}

// b was sent back, d is the squash commit of the pull request that fixes it.
func TestJudge_AMergedFixAnswersTheBack(t *testing.T) {
	ok := verdict("c", true, 1)
	for name, tc := range map[string]struct {
		verdicts           []Verdict
		candidate, blocked string
		why                Reason
	}{
		"ok after the back":           {[]Verdict{ok, ofB(sha("b"), false, 2), ofB(secondHead, true, 3)}, "d", "", ""},
		"back at an unknown commit":   {[]Verdict{ok, ofB(sha("b"), true, 1), ofB(sha("9"), false, 2), ofB(secondHead, true, 3)}, "d", "", ""},
		"ok before the back":          {[]Verdict{ok, ofB(secondHead, true, 2), ofB(sha("b"), false, 3)}, "", "b", ReasonBack},
		"back at the fix":             {[]Verdict{ok, ofB(sha("b"), false, 2), ofB(secondHead, false, 3)}, "", "b", ReasonBack},
		"back at the fix, then an ok": {[]Verdict{ok, ofB(firstHead, false, 2), ofB(secondHead, true, 3), ofB(sha("b"), true, 1)}, "d", "", ""},
		"ok at a replaced head":       {[]Verdict{ok, ofB(sha("b"), false, 2), ofB(firstHead, true, 3)}, "", "b", ReasonBack},
		"b was never reviewed":        {[]Verdict{ok, ofB(secondHead, true, 3)}, "", "b", ReasonNoReview},
		"an ok that does not count":   {[]Verdict{ok, ofB(sha("b"), false, 2), {TaskKey: "DEMO-B", SHA: secondHead, OK: true, Unknown: true, At: at(3)}}, "", "b", ReasonBack},
	} {
		t.Run(name, func(t *testing.T) {
			l := line("bcd")
			l.Commits[2].Keys = []string{"DEMO-B"}
			f := facts(l, tc.verdicts...)
			f.Merges = []Merge{{TaskKey: "DEMO-B", SHA: sha("d"), Head: secondHead, Commits: []string{firstHead}, Own: true}}
			want(t, Judge(f), tc.candidate, tc.blocked, tc.why)
		})
	}

	// The broken commit does not ship without its fix, and a commit of the task
	// that came after the fix is not vouched for.
	l := line("bde")
	l.Commits[1].Keys, l.Commits[2].Keys = []string{"DEMO-B"}, []string{"DEMO-B"}
	l.Commits[1].Checks = nil
	f := facts(l, ofB(sha("b"), false, 2), ofB(secondHead, true, 3))
	f.Merges = []Merge{{TaskKey: "DEMO-B", SHA: sha("d"), Head: secondHead, Own: true}}
	want(t, Judge(f), "", "e", ReasonNoReview)
	l.Commits[1].Checks = green()
	want(t, Judge(f), "d", "e", ReasonNoReview)
	f.Verdicts = append(f.Verdicts, ofB(sha("e"), false, 4))
	want(t, Judge(f), "", "b", ReasonBack) // e is not known to have code, so the back may be about the fix
	l.Commits[2].HasCode = true
	want(t, Judge(f), "d", "e", ReasonBack)
}

// A commit without a task that was sent back is cleared by its merged fix too.
func TestJudge_AMergedFixOfACommitWithoutATask(t *testing.T) {
	l := line("bd")
	l.Commits[0].Keys, l.Commits[1].Keys = nil, []string{"DEMO-B"}
	fixed := ofB(secondHead, true, 3)
	f := facts(l, ofB(sha("b"), false, 2), fixed)
	f.Merges = []Merge{{TaskKey: "DEMO-B", SHA: sha("d"), Head: secondHead, Own: true}}
	want(t, Judge(f), "", "b", ReasonBack)
	f.Verdicts[1].Codex = true
	want(t, Judge(f), "d", "", "")
}

func TestJudge_OnlyTheTaskOfThePullRequestNeedsAnOk(t *testing.T) {
	l := line("b")
	l.Commits[0].Keys = []string{"DEMO-B", "DEMO-X"}
	f := facts(l, ofB(secondHead, true, 1))
	of := func(own bool) {
		f.Merges = []Merge{{TaskKey: "DEMO-B", SHA: sha("b"), Head: secondHead, Own: own}, {TaskKey: "DEMO-X", SHA: sha("b"), Head: secondHead}}
	}
	of(false) // nothing says whose work it is
	want(t, Judge(f), "", "b", ReasonNoReview)
	of(true)
	a := Judge(f)
	want(t, a, "b", "", "")
	assert.Equal(t, []string{"DEMO-B"}, Standings(f, &a)[0].Tasks)

	// A "back" about this very work counts on whichever task it was given.
	f.Merges[0].Commits, f.Merges[1].Commits = []string{firstHead}, []string{firstHead}
	for _, at2 := range []string{sha("b"), secondHead, firstHead} {
		f.Verdicts = []Verdict{ofB(secondHead, true, 1), {TaskKey: "DEMO-X", SHA: at2, At: at(2)}}
		want(t, Judge(f), "", "b", ReasonBack)
	}
	f.Verdicts = []Verdict{ofB(secondHead, true, 1), {TaskKey: "DEMO-X", SHA: sha("9"), At: at(2)}}
	want(t, Judge(f), "b", "", "")
	f.Marks = []model.Mark{{Kind: model.KindHold, SHA: sha("b"), At: at(3)}}
	want(t, Judge(f), "", "b", ReasonHold)
}

// With a merge commit the head is on the line itself. The ok there answers a
// "back" at a commit that the branch does not have but the merge is built on.
func TestJudge_ATrueMergeOfAFix(t *testing.T) {
	l := line("bhm")
	for i := range l.Commits {
		l.Commits[i].Keys = []string{"DEMO-B"}
	}
	l.Commits[1].Parents = []string{l.Production}
	l.Commits[2].Parents = []string{sha("b"), sha("h")}
	f := facts(l, ofB(sha("b"), false, 2), ofB(sha("h"), true, 3))
	f.Merges = []Merge{{TaskKey: "DEMO-B", SHA: sha("m"), Head: sha("h"), Own: true}}
	want(t, Judge(f), "m", "", "")
}
