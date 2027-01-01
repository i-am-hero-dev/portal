package release

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/actor"
)

func codex(v Verdict) Verdict {
	v.Codex = true
	return v
}

// The commit in the middle changes only texts: it needs no ok, with or without a
// task, and no refusal stops it, as nothing of it is deployed. A hold does.
func TestJudge_TextOnly(t *testing.T) {
	text := func(keys ...string) *model.Line {
		l := line("bcd")
		l.Commits[1].Keys, l.Commits[1].FilesRead, l.Commits[1].TextOnly = keys, true, true
		return l
	}
	b, d := verdict("b", true, 1), verdict("d", true, 1)
	want(t, Judge(facts(text(), b, d)), "d", "", "")
	want(t, Judge(facts(text("DEMO-C"), b, d)), "d", "", "")
	want(t, Judge(facts(text("DEMO-C"), b, d, verdict("c", false, 2))), "d", "", "")
	back := Verdict{TaskKey: "DEMO-X", SHA: sha("c"), At: at(2)}
	want(t, Judge(facts(text(), b, d, back)), "d", "", "")

	f := facts(text(), b, d)
	f.Marks = []model.Mark{{Kind: model.KindHold, SHA: sha("c"), Reason: "wait", At: at(3)}}
	want(t, Judge(f), "b", "c", ReasonHold)

	// The code of the same task was refused, fixed and accepted; the text came later.
	l := line("abc")
	for i := range l.Commits {
		l.Commits[i].Keys = []string{"DEMO-A"}
	}
	l.Commits[2].TextOnly = true
	atB := Verdict{TaskKey: "DEMO-A", SHA: sha("b"), OK: true, At: at(2)}
	want(t, Judge(facts(l, verdict("a", false, 1), atB)), "c", "", "")
}

// A task that was sent back holds its commit of code, not the one that changes only
// a skill, whichever of the two the review named.
func TestJudge_ABackDoesNotHoldACommitThatShipsNothing(t *testing.T) {
	for file, held := range map[string]bool{".claude/skills/demo/SKILL.md": false, "docs/a.md": false, "internal/demo/rules.md": true, "main.go": true} {
		for _, named := range []string{"c", "e"} {
			t.Run(file+", back at "+named, func(t *testing.T) {
				l := line("bcde")
				for i, files := range map[int][]string{1: {file}, 3: {"main.go"}} {
					c := &l.Commits[i]
					c.Keys, c.FilesRead, c.TextOnly, c.HasCode = []string{"DEMO-T"}, true, model.TextOnly(files), model.HasCode(files)
				}
				f := facts(l, verdict("b", true, 1), verdict("d", true, 1), Verdict{TaskKey: "DEMO-T", SHA: sha(named), At: at(2)})
				a, all := Decide(f)
				assert.Equal(t, held, all[1].Block != nil)
				require.NotNil(t, all[3].Block, "the code of the task")
				assert.Equal(t, ReasonBack, all[3].Block.Reason)
				if held {
					want(t, a, "b", "c", ReasonBack)
				} else {
					want(t, a, "d", "e", ReasonBack)
				}
			})
		}
	}
}

// c has code and names no task.
func TestJudge_CodeWithoutATask(t *testing.T) {
	on := func(letter string, ok bool, minute int) Verdict {
		return Verdict{TaskKey: "DEMO-X", SHA: sha(letter), OK: ok, At: at(minute)}
	}
	for name, c := range map[string]struct {
		verdicts  []Verdict
		candidate string
		why       Reason
		detail    string
	}{
		"nobody reviewed it":        {nil, "", ReasonNoTask, "names no task of the project and changes more than texts"},
		"codex ok":                  {[]Verdict{codex(on("c", true, 2))}, "d", "", ""},
		"ok of another client":      {[]Verdict{on("c", true, 2)}, "", ReasonNoTask, "not of a Codex session"},
		"ok of an unknown reviewer": {[]Verdict{unknown(codex(on("c", true, 2)))}, "", ReasonNoTask, "does not know which session gave it"},
		"codex ok on the next one":  {[]Verdict{codex(on("d", true, 2))}, "", ReasonNoTask, ""},
		"codex back":                {[]Verdict{codex(on("c", false, 2))}, "", ReasonBack, ""},
		"back after the ok":         {[]Verdict{codex(on("c", true, 2)), on("c", false, 3)}, "", ReasonBack, ""},
		"codex ok after a back":     {[]Verdict{on("c", false, 2), codex(on("c", true, 3))}, "d", "", ""},
		"other ok after a back":     {[]Verdict{codex(on("c", false, 2)), on("c", true, 3)}, "", ReasonBack, ""},
		"back under another task":   {[]Verdict{codex(on("c", true, 2)), {TaskKey: "DEMO-Y", SHA: sha("c"), At: at(3)}}, "", ReasonBack, "on DEMO-Y, sent it back"},
		"ok under another task":     {[]Verdict{{TaskKey: "DEMO-Y", SHA: sha("c"), At: at(2)}, codex(on("c", true, 3))}, "d", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			l := line("bcd")
			l.Commits[1].Keys, l.Commits[1].FilesRead = nil, true
			f := facts(l, append(c.verdicts, verdict("b", true, 1), verdict("d", true, 1))...)
			a := Judge(f)
			if c.candidate != "" {
				want(t, a, c.candidate, "", "")
				assert.Equal(t, []string{"DEMO-X"}, Standings(f, &a)[1].Tasks, "the page of the task shows it")
				return
			}
			want(t, a, "b", "c", c.why)
			assert.Contains(t, a.Blocked.Detail, c.detail)
		})
	}
	l := line("b")
	l.Commits[0].Keys = nil
	a := Judge(facts(l))
	require.NotNil(t, a.Blocked)
	assert.Contains(t, a.Blocked.Detail, "its files are not read yet")
}

// The verdict on a commit without a task was given on a task that has a commit of
// its own: an ok says nothing about that one, a back holds the whole task, because no later commit names it.
func TestJudge_AnOkOnACommitWithoutATaskIsNotAboutTheTask(t *testing.T) {
	l := line("bc")
	l.Commits[1].Keys, l.Commits[1].FilesRead = nil, true
	onB := func(ok bool, minute int) Verdict {
		return codex(Verdict{TaskKey: "DEMO-B", SHA: sha("c"), OK: ok, At: at(minute)})
	}
	want(t, Judge(facts(l, onB(true, 5))), "", "b", ReasonNoReview)
	want(t, Judge(facts(l, verdict("b", false, 1), onB(true, 5))), "", "b", ReasonBack)
	want(t, Judge(facts(l, verdict("b", true, 1), onB(false, 5))), "", "b", ReasonBack)
	want(t, Judge(facts(l, verdict("b", true, 1), onB(false, 5), onB(true, 6))), "c", "", "")
	// The ok of another task lets c ship, the refusal of DEMO-B stays.
	other := onB(true, 6)
	other.TaskKey = "DEMO-Y"
	want(t, Judge(facts(l, verdict("b", true, 1), onB(false, 5), other)), "", "b", ReasonBack)
	assert.Contains(t, Judge(facts(l, onB(true, 5))).Blocked.Detail, "speaks for that one only")
	want(t, Judge(facts(l, verdict("b", true, 1), onB(true, 5))), "c", "", "")

	// The ok of the fix is about the state at d: c does not ship without it.
	l = line("cd")
	l.Commits[0].Keys, l.Commits[0].FilesRead = nil, true
	back := Verdict{TaskKey: "DEMO-D", SHA: sha("c"), At: at(1)}
	want(t, Judge(facts(l, back, codex(verdict("d", true, 2)))), "d", "", "")
	l.Commits[1].Checks = nil
	a := Judge(facts(l, back, codex(verdict("d", true, 2))))
	assert.Nil(t, a.Candidate)

	st := &State{Line: line("bc")}
	st.Line.Commits[1].Keys = nil
	assert.Equal(t, []string{sha("c")}, st.SpeaksFor("DEMO-B", sha("c")))
}

// Only what answers the refusal of c lets it ship.
func TestJudge_WhatClearsARefusedCommitWithoutATask(t *testing.T) {
	x := func(key, letter string, ok bool, minute int) Verdict {
		return codex(Verdict{TaskKey: key, SHA: sha(letter), OK: ok, At: at(minute)})
	}
	l := line("cd")
	for i := range l.Commits {
		l.Commits[i].Keys, l.Commits[i].FilesRead = nil, true
	}
	want(t, Judge(facts(l, x("DEMO-X", "c", false, 1), x("DEMO-X", "d", true, 2))), "", "c", ReasonBack)

	l.Commits[1].Keys = []string{"DEMO-X"}
	want(t, Judge(facts(l, x("DEMO-X", "c", false, 1), x("DEMO-X", "d", true, 2))), "d", "", "")
	want(t, Judge(facts(l, x("DEMO-X", "c", false, 1), Verdict{TaskKey: "DEMO-X", SHA: sha("d"), OK: true, At: at(2)})), "", "c", ReasonBack)
	st := &State{Line: l, Backs: []Verdict{x("DEMO-X", "c", false, 1)}}
	assert.Equal(t, []string{sha("c"), sha("d")}, st.SpeaksFor("DEMO-X", sha("d")), "the ok of the fix also accepts c")
	assert.Equal(t, []string{sha("d")}, (&State{Line: l}).SpeaksFor("DEMO-X", sha("d")))
	l.Commits[1].Keys = []string{"DEMO-Z"}
	want(t, Judge(facts(l, x("DEMO-X", "c", false, 1), x("DEMO-X", "d", true, 2))), "", "c", ReasonBack)
	l.Commits[1].Keys = []string{"DEMO-X"}
	want(t, Judge(facts(l, x("DEMO-X", "c", false, 1), x("DEMO-Y", "c", false, 2), x("DEMO-X", "d", true, 3))), "", "c", ReasonBack)
}

// The review of a task was made at a tip that changes only texts.
func TestJudge_AReviewAtATextOnlyTip(t *testing.T) {
	l := line("bc")
	l.Commits[1].Keys, l.Commits[1].FilesRead, l.Commits[1].TextOnly = nil, true, true
	atTip := Verdict{TaskKey: "DEMO-B", SHA: sha("c"), OK: true, At: at(2)}
	want(t, Judge(facts(l, atTip)), "c", "", "")
	atTip.OK = false
	want(t, Judge(facts(l, verdict("b", true, 1), atTip)), "", "b", ReasonBack)
}

func TestJudge_ApprovalOfACommitWithoutATask(t *testing.T) {
	l := line("c")
	l.Commits[0].Keys = nil
	back := Verdict{TaskKey: "DEMO-X", SHA: sha("c"), At: at(2)}
	for minute, by := range map[int]actor.Type{1: actor.TypeUser, 3: actor.TypeAgent} {
		f := facts(l, back)
		f.Marks = []model.Mark{{Kind: model.KindApproval, SHA: sha("c"), At: at(minute), ByType: by}}
		assert.NotNil(t, Judge(f).Candidate, "approved at %d by %s", minute, by)
	}
}

func TestStanding_Reviewable(t *testing.T) {
	for reason, want := range map[Reason]bool{ReasonNoReview: true, ReasonNoTask: true, ReasonBack: false, ReasonProduction: false} {
		assert.Equal(t, want, (&Standing{Block: &Block{Reason: reason}}).Reviewable(), reason)
	}
	assert.False(t, (&Standing{Block: &Block{Reason: ReasonNoTask}, Hold: &model.Mark{}}).Reviewable())
	assert.False(t, (&Standing{}).Reviewable())
}
