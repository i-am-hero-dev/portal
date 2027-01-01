package release

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/actor"
)

// b was sent back and accepted at d. c is green but has b without its fix, d is
// not green, e was sent back.
func TestJudge_SaysWhyAGreenCommitWasPassedOver(t *testing.T) {
	l := line("abcde")
	l.Commits[3].Keys = l.Commits[1].Keys
	l.Commits[3].Checks = nil
	okAtD := Verdict{TaskKey: "DEMO-B", SHA: sha("d"), OK: true, At: at(3)}
	f := facts(l, verdict("a", true, 1), verdict("b", false, 1), verdict("c", true, 2), okAtD, verdict("e", false, 4))

	a := Judge(f)
	want(t, a, "a", "e", ReasonBack)
	assert.Equal(t, "d", a.Checks.Commit.Title)
	require.NotNil(t, a.PassedOver)
	assert.Equal(t, "c", a.PassedOver.Commit.Title, "the newest one, not b")
	assert.Equal(t, "b", a.PassedOver.By.Commit.Title)
	assert.Equal(t, ReasonBack, a.PassedOver.By.Reason)
	assert.Equal(t, "d", a.PassedOver.AcceptedAt.Title)
	assert.Equal(t, "the checks are green, but it has bbbbbbbb of DEMO-B, and the ok was given at the later dddddddd. It needs no approval of its own", a.PassedOver.Detail)

	l.Commits[2].Checks = nil
	a = Judge(f)
	require.NotNil(t, a.PassedOver)
	assert.Equal(t, "b", a.PassedOver.Commit.Title)
	assert.Contains(t, a.PassedOver.Detail, "it is a commit of DEMO-B")

	l.Commits[1].Checks = nil
	assert.Nil(t, Judge(f).PassedOver, "only a green commit looks like the candidate")
}

func TestJudge_NothingWasPassedOver(t *testing.T) {
	l := line("bcd")
	l.Commits[2].Keys = l.Commits[0].Keys
	okAtD := Verdict{TaskKey: "DEMO-B", SHA: sha("d"), OK: true, At: at(3)}
	a := Judge(facts(l, verdict("b", false, 1), verdict("c", true, 2), okAtD))
	want(t, a, "d", "", "")
	assert.Nil(t, a.PassedOver, "older than the candidate")

	a = Judge(facts(line("bcd"), verdict("b", true, 1), verdict("d", true, 2)))
	want(t, a, "b", "c", ReasonNoReview)
	assert.Nil(t, a.PassedOver, "Blocked explains c and d")

	// c blocks by itself; that b in it was accepted later changes nothing.
	l = line("bcd")
	l.Commits[2].Keys = l.Commits[0].Keys
	l.Commits[0].Checks = nil
	a = Judge(facts(l, okAtD))
	want(t, a, "", "c", ReasonNoReview)
	assert.Nil(t, a.PassedOver)
}

// b is of two tasks: only the ones accepted later are named.
func TestJudge_PassedOverNamesTheTasksAcceptedLater(t *testing.T) {
	l := line("bcde")
	l.Commits[0].Keys = []string{"DEMO-1", "DEMO-2"}
	l.Commits[2].Checks, l.Commits[3].Checks = nil, nil
	ok := func(key, letter string) Verdict { return Verdict{TaskKey: key, SHA: sha(letter), OK: true, At: at(3)} }
	f := facts(l, ok("DEMO-1", "b"), ok("DEMO-2", "d"), verdict("c", true, 1), verdict("d", true, 1), verdict("e", true, 1))
	l.Commits[2].Keys, l.Commits[3].Keys = []string{"DEMO-2", "DEMO-D"}, []string{"DEMO-1", "DEMO-E"}
	f.Verdicts = append(f.Verdicts, ok("DEMO-1", "e"))
	f.Verdicts[len(f.Verdicts)-1].At = at(2)
	p := Judge(f).PassedOver
	require.NotNil(t, p)
	assert.Equal(t, []string{"DEMO-2"}, p.By.Tasks)
	assert.Equal(t, "the checks are green, but it has bbbbbbbb of DEMO-2, and the ok was given at the later dddddddd. It needs no approval of its own", p.Detail)

	f.Verdicts = f.Verdicts[1:] // the ok of DEMO-1 is only at e now
	p = Judge(f).PassedOver
	require.NotNil(t, p)
	assert.Equal(t, []string{"DEMO-1", "DEMO-2"}, p.By.Tasks)
	assert.Equal(t, "e", p.AcceptedAt.Title)
	assert.Contains(t, p.Detail, "of DEMO-1, DEMO-2, and the last ok it needed was given at the later eeeeeeee")
}

// Both tasks were accepted at d, the first one already at b.
func TestJudge_PassedOverLeavesOutATaskAcceptedTwice(t *testing.T) {
	l := line("bcd")
	l.Commits[0].Keys = []string{"DEMO-1", "DEMO-2"}
	l.Commits[2].Keys, l.Commits[2].Checks = l.Commits[0].Keys, nil
	ok := func(key, letter string, minute int) Verdict {
		return Verdict{TaskKey: key, SHA: sha(letter), OK: true, At: at(minute)}
	}
	f := facts(l, ok("DEMO-1", "b", 1), verdict("c", true, 2), ok("DEMO-1", "d", 3), ok("DEMO-2", "d", 3))
	p := Judge(f).PassedOver
	require.NotNil(t, p)
	assert.Equal(t, []string{"DEMO-2"}, p.By.Tasks)

	// A later refusal ends the approval of an agent, also for the task refused before it.
	f.Verdicts = []Verdict{{TaskKey: "DEMO-1", SHA: sha("b"), At: at(1)}, {TaskKey: "DEMO-2", SHA: sha("b"), At: at(3)}, verdict("c", true, 2), ok("DEMO-1", "d", 4), ok("DEMO-2", "d", 4)}
	f.Marks = []model.Mark{{Kind: model.KindApproval, SHA: sha("b"), At: at(2), ByType: actor.TypeAgent}}
	p = Judge(f).PassedOver
	require.NotNil(t, p)
	assert.Equal(t, []string{"DEMO-1", "DEMO-2"}, p.By.Tasks)
}

// m merges the side commit s of DEMO-1, which was refused and accepted there.
// DEMO-2 was refused at m itself and accepted at d: only that one is late.
func TestJudge_PassedOverAtACleanMerge(t *testing.T) {
	l := line("smd")
	l.Commits[0].Keys, l.Commits[0].OnBranch = []string{"DEMO-1"}, false
	l.Commits[1].Keys, l.Commits[1].CleanMerge = []string{"DEMO-1", "DEMO-2"}, true
	l.Commits[1].Parents = []string{sha("0"), sha("s")}
	l.Commits[2].Keys, l.Commits[2].Checks = []string{"DEMO-2"}, nil
	v := func(key, letter string, ok bool, minute int) Verdict {
		return Verdict{TaskKey: key, SHA: sha(letter), OK: ok, At: at(minute)}
	}
	p := Judge(facts(l, v("DEMO-1", "s", true, 1), v("DEMO-1", "s", false, 2), v("DEMO-1", "d", true, 3), v("DEMO-1", "s", true, 4), v("DEMO-2", "m", false, 2), v("DEMO-2", "d", true, 3))).PassedOver
	require.NotNil(t, p)
	assert.Equal(t, "m", p.Commit.Title)
	assert.Equal(t, []string{"DEMO-2"}, p.By.Tasks)
}
