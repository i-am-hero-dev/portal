package release

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release/model"
)

// A "back" at later work of the task leaves the earlier ok in force; any other
// one stops the task whatever commit it names.
func TestJudge_WhatABackLeavesAccepted(t *testing.T) {
	of := func(letter string, ok bool, minute int) Verdict {
		return Verdict{TaskKey: "DEMO-B", SHA: sha(letter), OK: ok, At: at(minute)}
	}
	l := line("bcde")
	for _, i := range []int{1, 3} {
		l.Commits[i].Keys = []string{"DEMO-B"} // b, c and e are of DEMO-B, d is not
	}
	for i := range l.Commits {
		l.Commits[i].HasCode = true
	}
	d := verdict("d", true, 1)
	for name, tc := range map[string]struct {
		verdicts           []Verdict
		candidate, blocked string
	}{
		"ok at c, back at e":                         {[]Verdict{d, of("c", true, 2), of("e", false, 3)}, "d", "e"},
		"refused first, accepted at c, back at e":    {[]Verdict{d, of("b", false, 1), of("c", true, 2), of("e", false, 3)}, "d", "e"},
		"two backs after the ok":                     {[]Verdict{d, of("c", true, 2), of("e", false, 3), of("e", false, 4)}, "d", "e"},
		"ok at b only, back at c":                    {[]Verdict{d, of("b", true, 2), of("c", false, 3)}, "b", "c"},
		"no work of the task since the ok":           {[]Verdict{d, of("c", true, 2), of("d", false, 3)}, "", "b"},
		"back at the accepted commit":                {[]Verdict{d, of("c", true, 2), of("c", false, 3)}, "", "b"},
		"back at an older commit":                    {[]Verdict{d, of("c", true, 2), of("b", false, 3)}, "", "b"},
		"back at the older one, then at a later one": {[]Verdict{d, of("c", true, 2), of("b", false, 3), of("e", false, 4)}, "", "b"},
		"back at a commit that is not on main":       {[]Verdict{d, of("c", true, 2), {TaskKey: "DEMO-B", SHA: "9999999", At: at(3)}}, "", "b"},
		"back at the moment of the ok":               {[]Verdict{d, of("e", true, 3), of("e", false, 3)}, "", "b"},
		"no ok before the back":                      {[]Verdict{d, of("e", false, 3)}, "", "b"},
		"an ok that does not count":                  {[]Verdict{d, {TaskKey: "DEMO-B", SHA: sha("c"), OK: true, Unknown: true, At: at(2)}, of("e", false, 3)}, "", "b"},
	} {
		t.Run(name, func(t *testing.T) { want(t, Judge(facts(l, tc.verdicts...)), tc.candidate, tc.blocked, ReasonBack) })
	}
	why := Judge(facts(l, d, of("c", true, 2), of("e", false, 3))).Blocked.Detail
	assert.Equal(t, "the newest review of DEMO-B sent it back at eeeeeeee, which has later work than its ok at cccccccc: that ok still counts", why)
	want(t, Judge(facts(l, d, of("c", true, 2), of("e", false, 3), of("e", true, 4))), "e", "", "")
}

// The reason names only an ok that no other refusal took away.
func TestJudge_NamesAnOkThatStillCounts(t *testing.T) {
	l := line("bcde")
	for i := range l.Commits {
		l.Commits[i].Keys, l.Commits[i].HasCode = []string{"DEMO-B"}, true
	}
	of := func(letter string, ok bool, minute int) Verdict {
		return Verdict{TaskKey: "DEMO-B", SHA: sha(letter), OK: ok, At: at(minute)}
	}
	a := Judge(facts(l, of("b", true, 1), of("c", true, 2), of("c", false, 3), of("e", false, 4)))
	want(t, a, "b", "c", ReasonBack)
	assert.Contains(t, a.Blocked.Detail, "its ok at bbbbbbbb")
}

// What came between is not known to have code, so the refusal may be about the
// accepted work: nothing seen in it, only texts, or a merge.
func TestJudge_ABackAfterNoNewCodeHoldsTheTask(t *testing.T) {
	back := Verdict{TaskKey: "DEMO-B", SHA: sha("c"), At: at(2)}
	for name, change := range map[string]func(c *model.Commit){
		"unread files": func(*model.Commit) {},
		"texts":        func(c *model.Commit) { c.FilesRead, c.TextOnly = true, true },
		"empty or cut": func(c *model.Commit) { c.FilesRead, c.CodeRead = true, true },
		"merge with changes, or one that cannot be told": func(c *model.Commit) { c.Parents, c.MergeRead = append(c.Parents, sha("9")), true },
		"unread merge": func(c *model.Commit) { c.Parents = append(c.Parents, sha("9")) },
		"clean merge":  func(c *model.Commit) { c.Parents, c.MergeRead, c.CleanMerge = append(c.Parents, sha("9")), true, true },
	} {
		t.Run(name, func(t *testing.T) {
			l := line("bc")
			l.Commits[1].Keys = l.Commits[0].Keys
			change(&l.Commits[1])
			want(t, Judge(facts(l, verdict("b", true, 1), back)), "", "b", ReasonBack)
		})
	}
}

// Two sides of a task were accepted, their merge was not: neither side is later
// work than the other.
func TestJudge_ARefusedMergeHoldsBothSides(t *testing.T) {
	c := func(letter string, parents ...string) model.Commit {
		return model.Commit{SHA: sha(letter), Title: letter, Parents: parents, ChecksRead: true, Checks: green(), Keys: []string{"DEMO-B"}}
	}
	m := c("d", sha("b"), sha("c"))
	m.MergeRead, m.CleanMerge = true, true
	commits, ok := model.Arrange([]model.Commit{c("b", sha("0")), c("c", sha("0")), m}, sha("0"), sha("d"))
	require.True(t, ok)
	l := &model.Line{Production: sha("0"), Base: sha("0"), Commits: commits, Total: 3, Heads: []string{sha("b"), sha("c"), sha("d")}}
	of := func(letter string, ok bool, minute int) Verdict {
		return Verdict{TaskKey: "DEMO-B", SHA: sha(letter), OK: ok, At: at(minute)}
	}
	a := Judge(facts(l, of("c", true, 1), of("b", true, 2), of("d", false, 3)))
	assert.Nil(t, a.Candidate)
	assert.Equal(t, ReasonBack, a.Blocked.Reason)
}
