package release

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/actor"
)

// a and b are commits of one task, both sent back. b is approved, but not a.
func TestStandings_AnApprovedCommitFreesTheEarlierOnes(t *testing.T) {
	approved := func(task string, minute int) model.Mark {
		return model.Mark{Kind: model.KindApproval, SHA: sha("c"), TaskKey: task, At: at(minute)}
	}
	back := func(letter string, minute int) Verdict {
		return Verdict{TaskKey: "DEMO-A", SHA: sha(letter), At: at(minute)}
	}
	for name, tc := range map[string]struct {
		change func(l *model.Line, f *Facts)
		want   []Freed
	}{
		"approved alone":        {func(*model.Line, *Facts) {}, []Freed{{TaskKey: "DEMO-A"}}},
		"not approved":          {func(_ *model.Line, f *Facts) { f.Marks = nil }, nil},
		"approved for the task": {func(_ *model.Line, f *Facts) { f.Marks[0] = approved("DEMO-A", 3) }, nil},
		"sent back again since": {func(_ *model.Line, f *Facts) { f.Verdicts = append(f.Verdicts, back("c", 4)) }, []Freed{{TaskKey: "DEMO-A"}}},
		"sent back again since an agent approved it": {func(_ *model.Line, f *Facts) {
			f.Marks[0].ByType = actor.TypeAgent
			f.Verdicts = append(f.Verdicts, back("c", 4))
		}, nil},
		"the approved one is held": {func(_ *model.Line, f *Facts) {
			f.Marks = append(f.Marks, model.Mark{Kind: model.KindHold, SHA: sha("c"), At: at(4)})
		}, nil},
		"the earlier one is on hold": {func(_ *model.Line, f *Facts) {
			f.Marks = append(f.Marks, model.Mark{Kind: model.KindHold, SHA: sha("b"), At: at(4)})
		}, nil},
		"the earlier is of another": {func(l *model.Line, _ *Facts) { l.Commits[0].Keys = []string{"DEMO-B"} }, nil},
		"the earlier is of two":     {func(l *model.Line, _ *Facts) { l.Commits[0].Keys = []string{"DEMO-A", "DEMO-B"} }, nil},
		"the other of the two has its ok": {func(l *model.Line, f *Facts) {
			l.Commits[0].Keys = []string{"DEMO-A", "DEMO-B"}
			f.Verdicts = append(f.Verdicts, Verdict{TaskKey: "DEMO-B", SHA: sha("b"), OK: true, At: at(2)})
		}, []Freed{{TaskKey: "DEMO-A"}}},
		"the earlier names no task": {func(l *model.Line, _ *Facts) { l.Commits[0].Keys = nil }, []Freed{{TaskKey: "DEMO-A"}}},
		"on a sibling branch":       {func(l *model.Line, _ *Facts) { l.Commits[1].Parents = []string{sha("0")} }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			l := line("bc")
			l.Commits[0].Keys, l.Commits[1].Keys = []string{"DEMO-A"}, []string{"DEMO-A"}
			f := facts(l, back("b", 1), back("c", 1))
			f.Marks = []model.Mark{approved("", 3)}
			tc.change(l, f)
			_, all := Decide(f)
			assert.Equal(t, tc.want, all[1].Frees)
			assert.Nil(t, all[0].Frees)
			if tc.want != nil { // and the approval does what is offered
				f.Marks = append(f.Marks, approved("DEMO-A", 5))
				want(t, Judge(f), "c", "", "")
			}
		})
	}
}

// b and c are held, d of DEMO-A is approved alone. An approval of DEMO-A at d frees
// c; what is said to hold d all the same must hold it.
func TestStandings_WhatStillHoldsAfterTheApproval(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(l *model.Line, f *Facts)
		after  string
	}{
		"nothing": {func(l *model.Line, _ *Facts) { l.Commits[0].Keys = []string{"DEMO-A"} }, ""},
		"by its pull request": {func(l *model.Line, f *Facts) {
			l.Commits[0].Keys = nil
			f.Merges = []Merge{{TaskKey: "DEMO-A", SHA: sha("b"), Head: sha("x"), Own: true}}
		}, ""},
		"another task": {func(*model.Line, *Facts) {}, "b"},
		"on hold": {func(l *model.Line, f *Facts) {
			l.Commits[0].Keys = []string{"DEMO-A"}
			f.Marks = append(f.Marks, model.Mark{Kind: model.KindHold, SHA: sha("b"), At: at(4)})
		}, "b"},
		"a sibling branch": {func(l *model.Line, _ *Facts) {
			l.Commits[0].Keys, l.Commits[1].Parents = []string{"DEMO-A"}, []string{sha("0")}
		}, "b"},
	} {
		t.Run(name, func(t *testing.T) {
			l := line("bcd")
			l.Commits[1].Keys, l.Commits[2].Keys = []string{"DEMO-A"}, []string{"DEMO-A"}
			f := facts(l, Verdict{TaskKey: "DEMO-A", SHA: sha("b"), At: at(1)}, Verdict{TaskKey: "DEMO-A", SHA: sha("c"), At: at(1)}, Verdict{TaskKey: "DEMO-A", SHA: sha("d"), At: at(1)})
			f.Marks = []model.Mark{{Kind: model.KindApproval, SHA: sha("d"), At: at(3)}}
			tc.change(l, f)
			_, all := Decide(f)
			freed := all[2].Freed("DEMO-A")
			require.NotNil(t, freed)
			f.Marks = append(f.Marks, model.Mark{Kind: model.KindApproval, SHA: sha("d"), TaskKey: "DEMO-A", At: at(5)})
			a := Judge(f)
			if tc.after == "" {
				assert.Nil(t, freed.After)
				want(t, a, "d", "", "")
				return
			}
			require.NotNil(t, freed.After)
			assert.Equal(t, sha(tc.after), freed.After.SHA)
			require.NotNil(t, a.Blocked)
			assert.Equal(t, freed.After.SHA, a.Blocked.Commit.SHA)
		})
	}
}

// Every mix of up to three verdicts on b and c, c approved and built on b or beside it:
// the approval is offered exactly when it lets b ship.
func TestStandings_TheOfferIsWhatTheApprovalDoes(t *testing.T) {
	verdicts := make([]Verdict, 0, 12)
	for _, v := range []Verdict{{TaskKey: "DEMO-A"}, {TaskKey: "DEMO-B"}} {
		for _, letter := range []string{"b", "c"} {
			for _, kind := range []Verdict{{}, {OK: true}, {OK: true, Codex: true}} {
				v.SHA, v.OK, v.Codex = sha(letter), kind.OK, kind.Codex
				verdicts = append(verdicts, v)
			}
		}
	}
	offered, refused := 0, 0
	check := func(keys []string, texts, beside bool, given []Verdict) {
		l := line("bc")
		l.Commits[0].Keys, l.Commits[0].TextOnly, l.Commits[1].Keys = keys, texts, []string{"DEMO-A"}
		if beside {
			l.Commits[1].Parents = []string{sha("0")}
		}
		f := facts(l, given...)
		f.Marks = []model.Mark{{Kind: model.KindApproval, SHA: sha("c"), At: at(10)}}
		_, all := Decide(f)
		freed := all[1].Freed("DEMO-A")
		if all[0].Block == nil {
			assert.Nil(t, freed)
			return
		}
		f.Marks = append(f.Marks, model.Mark{Kind: model.KindApproval, SHA: sha("c"), TaskKey: "DEMO-A", At: at(11)})
		_, after := Decide(f)
		if assert.Equal(t, after[0].Block == nil, freed != nil, "%v texts=%v beside=%v %+v", keys, texts, beside, given); freed != nil {
			assert.Nil(t, freed.After)
			offered++
		} else {
			refused++
		}
	}
	for _, keys := range [][]string{nil, {"DEMO-A"}, {"DEMO-B"}, {"DEMO-A", "DEMO-B"}} {
		for _, texts := range []bool{false, true} {
			var add func(given []Verdict)
			add = func(given []Verdict) {
				check(keys, texts, false, given)
				check(keys, texts, true, given)
				if len(given) == 3 {
					return
				}
				for _, v := range verdicts {
					v.At = at(len(given) + 1)
					add(append(given[:len(given):len(given)], v))
				}
			}
			add(nil)
		}
	}
	assert.Greater(t, offered, 1000)
	assert.Greater(t, refused, 1000)
}
