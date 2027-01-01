package release

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release/model"
)

// b, c and d are commits of DEMO-A, each sent back; e is of another task and has
// its ok. The owner approves on the page of DEMO-A.
func TestJudge_ApprovalOnTheTaskPage(t *testing.T) {
	l := line("bcde")
	for i := range 3 {
		l.Commits[i].Keys = []string{"DEMO-A"}
	}
	back := func(letter string, minute int) Verdict {
		return Verdict{TaskKey: "DEMO-A", SHA: sha(letter), At: at(minute)}
	}
	backs := []Verdict{back("b", 1), back("c", 2), back("d", 3), verdict("e", true, 1)}
	approval := func(letter, key string, minute int) model.Mark {
		return model.Mark{Kind: model.KindApproval, SHA: sha(letter), TaskKey: key, At: at(minute)}
	}
	over := at(6)
	withdrawn := approval("d", "DEMO-A", 5)
	withdrawn.ClearedAt = &over
	hold := model.Mark{Kind: model.KindHold, SHA: sha("c"), Reason: "wait", At: at(4)}
	for name, c := range map[string]struct {
		marks              []model.Mark
		later              []Verdict
		candidate, blocked string
		why                Reason
	}{
		"nothing approved":         {nil, nil, "", "b", ReasonBack},
		"the newest one":           {[]model.Mark{approval("d", "DEMO-A", 5)}, nil, "e", "", ""},
		"not on the page":          {[]model.Mark{approval("d", "", 5)}, nil, "", "b", ReasonBack},
		"an earlier one":           {[]model.Mark{approval("c", "DEMO-A", 5)}, nil, "c", "d", ReasonBack},
		"withdrawn":                {[]model.Mark{withdrawn}, nil, "", "b", ReasonBack},
		"on another task's page":   {[]model.Mark{approval("d", "DEMO-E", 5)}, nil, "", "b", ReasonBack},
		"sent back after it":       {[]model.Mark{approval("d", "DEMO-A", 5)}, []Verdict{back("d", 7)}, "e", "", ""},
		"an earlier one since":     {[]model.Mark{approval("d", "DEMO-A", 5)}, []Verdict{back("b", 7)}, "e", "", ""},
		"the newer work since":     {[]model.Mark{approval("c", "DEMO-A", 5)}, []Verdict{back("d", 7)}, "c", "d", ReasonBack},
		"withdrawn after the back": {[]model.Mark{withdrawn}, []Verdict{back("d", 7)}, "", "b", ReasonBack},
		"a hold on an earlier one": {[]model.Mark{approval("d", "DEMO-A", 5), hold}, nil, "", "c", ReasonHold},
	} {
		t.Run(name, func(t *testing.T) {
			f := facts(l, append(append([]Verdict{}, backs...), c.later...)...)
			f.Marks = c.marks
			n := len(f.Verdicts)
			want(t, Judge(f), c.candidate, c.blocked, c.why)
			assert.Len(t, f.Verdicts, n)
		})
	}
}

// A review of DEMO-B sent back a commit of texts of DEMO-C. It is then shown
// with DEMO-B too, but it is no work of DEMO-B: an approval there is about it alone.
func TestTakesTask_NotForAReviewAlone(t *testing.T) {
	l := line("bc")
	l.Commits[1].TextOnly = true
	f := facts(l, verdict("b", false, 1), Verdict{TaskKey: "DEMO-B", SHA: sha("c"), At: at(2)})
	_, all := Decide(f)
	assert.Equal(t, []string{"DEMO-C", "DEMO-B"}, all[1].Tasks)
	for key, takes := range map[string]bool{"DEMO-B": false, "DEMO-C": true, "DEMO-X": false} {
		assert.Equal(t, takes, all[1].TakesTask(key), key)
		assert.Equal(t, takes, f.TakesTask(1, key), key)
	}
	assert.True(t, f.TakesTask(0, "DEMO-B"))
}

// b and c are commits of one task on two branches, d merges them. An approval of c
// says nothing about b.
func TestJudge_ApprovalDoesNotCoverASiblingBranch(t *testing.T) {
	c := func(letter string, parents ...string) model.Commit {
		return model.Commit{SHA: sha(letter), Title: letter, Parents: parents, ChecksRead: true, Checks: green(), Keys: []string{"DEMO-A"}}
	}
	commits, ok := model.Arrange([]model.Commit{c("b", sha("0")), c("c", sha("0")), c("d", sha("b"), sha("c"))}, sha("0"), sha("d"))
	require.True(t, ok)
	l := &model.Line{Production: sha("0"), Base: sha("0"), Commits: commits, Total: 3, Heads: []string{sha("b"), sha("d")}}
	backs := []Verdict{{TaskKey: "DEMO-A", SHA: sha("b"), At: at(1)}, {TaskKey: "DEMO-A", SHA: sha("c"), At: at(1)}}
	// Also when d is the merge of a pull request that ends with c: an ok of a review
	// there is about the whole pull request, the owner was asked about c.
	for name, merges := range map[string][]Merge{"pushed": nil, "a pull request": {{TaskKey: "DEMO-A", SHA: sha("d"), Head: sha("c"), Own: true}}} {
		t.Run(name, func(t *testing.T) {
			f := facts(l, backs...)
			f.Merges = merges
			f.Marks = []model.Mark{{Kind: model.KindApproval, SHA: sha("c"), TaskKey: "DEMO-A", At: at(2)}}
			a, all := Decide(f)
			want(t, a, "", "b", ReasonBack)
			for i, s := range all {
				assert.Equal(t, s.Commit.SHA == sha("c"), s.Block == nil, i)
			}
			st := &State{Line: l, Backs: backs, Merges: merges}
			assert.Equal(t, []string{sha("c")}, st.ApprovalCovers("DEMO-A", sha("c")))
			assert.Len(t, st.ApprovalCovers("DEMO-A", sha("d")), 3)
			if merges != nil {
				assert.Len(t, st.SpeaksFor("DEMO-A", sha("c")), 3, "an ok of a review")
			}
			f.Marks[0].SHA = sha("d")
			want(t, Judge(f), "d", "", "")
		})
	}
}

// The approved commit is not green: the earlier ones do not ship without it.
func TestJudge_ApprovalOnTheTaskPageShipsTogether(t *testing.T) {
	l := line("bc")
	l.Commits[1].Keys, l.Commits[1].Checks = l.Commits[0].Keys, nil
	f := facts(l, verdict("b", false, 1))
	f.Marks = []model.Mark{{Kind: model.KindApproval, SHA: sha("c"), TaskKey: "DEMO-B", At: at(2)}}
	a := Judge(f)
	want(t, a, "", "", "")
	assert.Equal(t, "c", a.Checks.Commit.Title)
}
