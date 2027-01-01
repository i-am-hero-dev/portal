package release

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/dockertool"
)

// Production is 0. Main got b, then a merge m of the side commits x and y; x is
// older than b. y was reviewed: that says nothing about b.
func TestJudge_MergeCommit(t *testing.T) {
	c := func(letter, key string, parents ...string) model.Commit {
		out := model.Commit{SHA: sha(letter), Title: letter, ChecksRead: true, Checks: green(), Keys: []string{key}}
		for _, p := range parents {
			out.Parents = append(out.Parents, sha(p))
		}
		return out
	}
	commits, ok := model.Arrange([]model.Commit{
		c("a", "DEMO-1", "0"), c("b", "DEMO-1", "0"), c("c", "DEMO-1", "a"), c("d", "DEMO-1", "b", "c"),
	}, sha("0"), sha("d"))
	require.True(t, ok)
	var order string
	for i := range commits {
		order += fmt.Sprintf("%s%v ", commits[i].Title, commits[i].OnBranch)
	}
	assert.Equal(t, "btrue afalse cfalse dtrue ", order)
	l := &model.Line{Production: sha("0"), Base: sha("0"), Commits: commits, Total: 4, Heads: []string{sha("b"), sha("d")}}

	side := Verdict{TaskKey: "DEMO-1", SHA: sha("c"), OK: true, At: at(1)}
	want(t, Judge(facts(l, side)), "", "b", ReasonNoReview)
	onB := Verdict{TaskKey: "DEMO-1", SHA: sha("b"), OK: true, At: at(1)}
	want(t, Judge(facts(l, side, onB)), "b", "d", ReasonNoReview)
	f := facts(l, side, onB)
	f.Merges = []Merge{{TaskKey: "DEMO-1", SHA: sha("d"), Head: sha("c")}}
	want(t, Judge(f), "d", "", "")
}

func TestArrange_ProductionOffTheBranch(t *testing.T) {
	commits := []model.Commit{{SHA: sha("b"), Parents: []string{sha("9")}}}
	_, ok := model.Arrange(commits, sha("0"), sha("b"))
	assert.False(t, ok)
	// A broken list with a cycle ends too.
	model.Arrange([]model.Commit{
		{SHA: sha("a"), Parents: []string{sha("b")}}, {SHA: sha("b"), Parents: []string{sha("a"), sha("0")}},
	}, sha("0"), sha("a"))
	out, ok := model.Arrange(nil, sha("0"), sha("0"))
	assert.True(t, ok)
	assert.Empty(t, out)
}

// Production 0 was on main when a local line a was merged with it and pushed: 0
// is the second parent of the merge b. A commit c followed.
func TestJudge_ProductionIsTheSecondParentOfAMerge(t *testing.T) {
	c := func(letter, key string, parents ...string) model.Commit {
		return model.Commit{SHA: sha(letter), Title: letter, Parents: parents, ChecksRead: true, Checks: green(), Keys: []string{key}}
	}
	commits, ok := model.Arrange([]model.Commit{
		c("c", "DEMO-3", sha("b")), c("b", "DEMO-2", sha("a"), sha("0")), c("a", "DEMO-1", sha("9")),
	}, sha("0"), sha("c"))
	require.True(t, ok)
	require.Len(t, commits, 3)
	assert.Equal(t, []string{"a", "b", "c"}, []string{commits[0].Title, commits[1].Title, commits[2].Title})
	l := &model.Line{Production: sha("0"), Base: sha("0"), Commits: commits, Total: 3, Heads: []string{sha("a"), sha("b"), sha("c")}}

	okA := Verdict{TaskKey: "DEMO-1", SHA: sha("a"), OK: true, At: at(1)}
	okB := Verdict{TaskKey: "DEMO-2", SHA: sha("b"), OK: true, At: at(1)}
	okC := Verdict{TaskKey: "DEMO-3", SHA: sha("c"), OK: true, At: at(1)}
	want(t, Judge(facts(l, okB, okC)), "", "a", ReasonNoReview)
	// a lacks production: to ship it would be a step back.
	want(t, Judge(facts(l, okA)), "", "b", ReasonNoReview)
	want(t, Judge(facts(l, okA, okB)), "b", "c", ReasonNoReview)
	want(t, Judge(facts(l, okA, okB, okC)), "c", "", "")
}

// b and x are reviewed, m merges them and names no task.
func TestJudge_MergeWithoutATask(t *testing.T) {
	c := func(letter string, keys []string, parents ...string) model.Commit {
		return model.Commit{SHA: sha(letter), Title: letter, Parents: parents, ChecksRead: true, Checks: green(), Keys: keys}
	}
	judged := func(clean bool, keys []string, vs ...Verdict) Answer {
		m := c("d", keys, sha("b"), sha("c"))
		m.MergeRead, m.CleanMerge = true, clean
		commits, ok := model.Arrange([]model.Commit{c("b", []string{"DEMO-B"}, sha("0")), c("c", []string{"DEMO-C"}, sha("0")), m}, sha("0"), sha("d"))
		require.True(t, ok)
		return Judge(facts(&model.Line{Production: sha("0"), Base: sha("0"), Commits: commits, Total: 3, Heads: []string{sha("b"), sha("d")}}, vs...))
	}
	okB, okC := verdict("b", true, 1), verdict("c", true, 1)
	want(t, judged(true, nil, okB, okC), "d", "", "")
	want(t, judged(true, nil, okB), "b", "c", ReasonNoReview)
	want(t, judged(true, nil, okC), "", "b", ReasonNoReview)
	want(t, judged(true, []string{"DEMO-B"}, okB, okC), "d", "", "")
	want(t, judged(true, []string{"DEMO-B"}, okB, okC, verdict("b", false, 2)), "", "b", ReasonBack)
	want(t, judged(true, []string{"DEMO-B"}, verdict("b", false, 0), okB, okC), "d", "", "")

	a := judged(false, nil, okB, okC)
	want(t, a, "b", "d", ReasonNoTask)
	assert.Contains(t, a.Blocked.Detail, "resolved conflict")
	want(t, judged(false, []string{"DEMO-B"}, okB, okC), "b", "d", ReasonNoReview)
}

// Both sides are right alone, but the reviewer refused their merge d. The fix e
// was accepted and is not green yet: d must not ship without it.
func TestJudge_ARefusedMergeWaitsForItsFix(t *testing.T) {
	for _, keys := range [][]string{{"DEMO-M"}, nil} {
		c := func(letter string, keys []string, parents ...string) model.Commit {
			return model.Commit{SHA: sha(letter), Title: letter, Parents: parents, ChecksRead: true, Checks: green(), Keys: keys}
		}
		d := c("d", keys, sha("b"), sha("c"))
		d.MergeRead, d.CleanMerge = true, true
		commits, ok := model.Arrange([]model.Commit{c("b", []string{"DEMO-M"}, sha("0")), c("c", []string{"DEMO-C"}, sha("0")), d, c("e", []string{"DEMO-M"}, sha("d"))}, sha("0"), sha("e"))
		require.True(t, ok)
		commits[3].Checks = nil
		l := &model.Line{Production: sha("0"), Base: sha("0"), Commits: commits, Total: 4, Heads: []string{sha("d"), sha("e")}}
		of := func(letter string, ok bool, minute int) Verdict {
			return Verdict{TaskKey: "DEMO-M", SHA: sha(letter), OK: ok, At: at(minute)}
		}
		vs := []Verdict{of("b", true, 1), verdict("c", true, 1), of("d", false, 2), of("b", true, 3), of("e", true, 4)}
		a := Judge(facts(l, vs...))
		assert.Nil(t, a.Candidate, keys)
		commits[3].Checks = green()
		want(t, Judge(facts(l, vs...)), "e", "", "")
		want(t, Judge(facts(l, vs[:4]...)), "", "d", ReasonBack)
	}
}

func TestCommonAncestor(t *testing.T) {
	c := func(letter string, parents ...string) model.Commit {
		return model.Commit{SHA: letter, Parents: parents}
	}
	for name, tc := range map[string]struct {
		commits []model.Commit
		a, b    string
		want    string
	}{
		"production":                {[]model.Commit{c("a", "0"), c("b", "0")}, "a", "b", "0"},
		"a commit after it":         {[]model.Commit{c("a", "0"), c("b", "a"), c("c", "a")}, "b", "c", "a"},
		"one is built on the other": {[]model.Commit{c("a", "0"), c("b", "a")}, "a", "b", "a"},
		"an older line":             {[]model.Commit{c("a", "8")}, "a", "0", "8"},
		"an older line, longer":     {[]model.Commit{c("a", "8"), c("b", "a"), c("c", "a", "0")}, "b", "c", "a"},
		"several older ones":        {[]model.Commit{c("a", "8", "7")}, "a", "0", ""},
		"two old lines":             {[]model.Commit{c("a", "8"), c("b", "7")}, "a", "b", ""},
		"crossed":                   {[]model.Commit{c("a", "0"), c("b", "0"), c("c", "a", "b"), c("d", "b", "a")}, "c", "d", ""},
	} {
		assert.Equal(t, tc.want, model.CommonAncestor(tc.commits, "0", tc.a, tc.b), name)
		assert.Equal(t, tc.want, model.CommonAncestor(tc.commits, "0", tc.b, tc.a), name)
	}
}

func TestLine_FindRefusesAnAmbiguousSHA(t *testing.T) {
	l := &model.Line{Commits: []model.Commit{{SHA: "abcdef1" + strings.Repeat("0", 33)}, {SHA: "abcdef1" + strings.Repeat("1", 33)}}}
	assert.Equal(t, -1, l.Find("abcdef1"))
	assert.Equal(t, 1, l.Find("ABCDEF11"))
	assert.Equal(t, -1, l.Find("abc"))
}

func TestJudge_FiveHundredCommitsAreFast(t *testing.T) {
	l := &model.Line{Production: "p", Base: "p"}
	vs := make([]Verdict, 0, model.MaxCommits)
	parent := "p"
	for i := range model.MaxCommits {
		id := fmt.Sprintf("%040x", i+1)
		key := fmt.Sprintf("DEMO-%d", i)
		l.Commits = append(l.Commits, model.Commit{SHA: id, Parents: []string{parent}, OnBranch: true, Keys: []string{key}})
		vs = append(vs, Verdict{TaskKey: key, SHA: id, OK: true, At: at(1)})
		parent = id
		l.Heads = append(l.Heads, id)
	}
	f := facts(l, vs...)
	var a Answer
	dockertool.WithinBudget(t, time.Second, func() { a = Judge(f) })
	assert.Nil(t, a.Candidate, "nothing is green")
}
