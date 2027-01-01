package release

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/actor"
)

// sha makes a full commit id from one letter.
func sha(letter string) string { return strings.Repeat(letter, 40) }

func at(minute int) time.Time { return time.Date(2026, 12, 1, 10, minute, 0, 0, time.UTC) }

func green() []model.Check {
	return []model.Check{{Name: "tests", Status: "completed", Conclusion: "success"}}
}

// line is main from production "0" with one commit per letter; the commit of
// letter b belongs to task DEMO-B, and so on. All are green.
func line(letters string) *model.Line {
	l := &model.Line{Production: sha("0"), Base: sha("0"), Branch: "main"}
	parent := sha("0")
	for _, x := range strings.Split(letters, "") {
		l.Commits = append(l.Commits, model.Commit{
			SHA: sha(x), Title: x, Parents: []string{parent}, OnBranch: true, ChecksRead: true, Checks: green(), Keys: []string{"DEMO-" + strings.ToUpper(x)},
		})
		parent = sha(x)
		l.Heads = append(l.Heads, parent)
	}
	l.Total, l.Head = len(l.Commits), parent
	return l
}

func verdict(letter string, ok bool, minute int) Verdict {
	return Verdict{TaskKey: "DEMO-" + strings.ToUpper(letter), SHA: sha(letter), OK: ok, At: at(minute)}
}

func facts(l *model.Line, vs ...Verdict) *Facts {
	return &Facts{Line: l, Checks: []string{"tests"}, Verdicts: vs}
}

// want checks the candidate ("" = none) and the first blocking commit.
func want(t *testing.T, a Answer, candidate, blocked string, why Reason) {
	t.Helper()
	got := ""
	if a.Candidate != nil {
		got = a.Candidate.Title
	}
	assert.Equal(t, candidate, got, "candidate")
	if blocked == "" {
		assert.Nil(t, a.Blocked)
		return
	}
	require.NotNil(t, a.Blocked)
	assert.Equal(t, blocked, a.Blocked.Commit.Title, "blocking commit")
	assert.Equal(t, why, a.Blocked.Reason)
}

func TestJudge_UnreviewedHoldsTheRest(t *testing.T) {
	a := Judge(facts(line("bcd"), verdict("b", true, 1), verdict("d", true, 2)))
	want(t, a, "b", "c", ReasonNoReview)
	a = Judge(facts(line("bcd"), verdict("b", true, 1), verdict("c", true, 3), verdict("d", true, 2)))
	want(t, a, "d", "", "")
}

func TestJudge_VerdictBelongsToItsCommit(t *testing.T) {
	l := line("bcd")
	l.Commits[2].Keys = l.Commits[0].Keys // d is a later commit of b's task
	want(t, Judge(facts(l, verdict("b", true, 1), verdict("c", true, 1))), "c", "d", ReasonNoReview)

	atD := Verdict{TaskKey: "DEMO-B", SHA: "ddddddd", OK: true, At: at(5)}
	want(t, Judge(facts(l, atD, verdict("c", true, 1))), "d", "", "")

	noSHA := Verdict{TaskKey: "DEMO-B", OK: true, At: at(5)}
	a := Judge(facts(l, noSHA, verdict("c", true, 1)))
	want(t, a, "", "b", ReasonNoReview)
	assert.Contains(t, a.Blocked.Detail, "names no commit")

	// A refusal stops the task whichever commit it names, but it must name one: a
	// late "back" of a review that was replaced has none and undoes no ok.
	late := Verdict{TaskKey: "DEMO-B", At: at(6)}
	want(t, Judge(facts(l, atD, verdict("c", true, 1), late)), "d", "", "")
	want(t, Judge(facts(l, verdict("c", true, 1), late)), "", "b", ReasonNoReview)
	back := Verdict{TaskKey: "DEMO-B", SHA: "9999999", At: at(6)}
	want(t, Judge(facts(l, atD, verdict("c", true, 1), back)), "", "b", ReasonBack)
	back.At = at(4)
	want(t, Judge(facts(l, atD, verdict("c", true, 1), back)), "d", "", "")

	other := Verdict{TaskKey: "DEMO-X", SHA: sha("d"), OK: true, At: at(5)}
	want(t, Judge(facts(l, other)), "", "b", ReasonNoReview)
}

// b was sent back and fixed by d. Together they ship; b alone does not.
func TestJudge_FixDoesNotVouchForTheBrokenCommitAlone(t *testing.T) {
	l := line("bcd")
	l.Commits[2].Keys = l.Commits[0].Keys
	vs := []Verdict{verdict("b", false, 1), verdict("c", true, 2), {TaskKey: "DEMO-B", SHA: sha("d"), OK: true, At: at(3)}}
	want(t, Judge(facts(l, vs...)), "d", "", "")

	l.Commits[2].Checks = nil
	a := Judge(facts(l, vs...))
	want(t, a, "", "", "")
	assert.Equal(t, "d", a.Checks.Commit.Title)

	want(t, Judge(facts(line("b"), verdict("b", true, 1), verdict("b", false, 2))), "", "b", ReasonBack)
}

func TestJudge_Checks(t *testing.T) {
	run := func(name, status, conclusion string) model.Check {
		return model.Check{Name: name, Status: status, Conclusion: conclusion}
	}
	for name, tc := range map[string]struct {
		have []model.Check
		says string
	}{
		"nothing ran":           {nil, "tests did not run"},
		"only build":            {[]model.Check{run("build", "completed", "success")}, "tests did not run"},
		"still runs":            {[]model.Check{run("tests", "in_progress", "")}, "tests has not finished"},
		"cancelled":             {[]model.Check{run("tests", "completed", "cancelled")}, "tests was cancelled"},
		"failed":                {[]model.Check{run("tests", "completed", "failure")}, "tests failed"},
		"timed out":             {[]model.Check{run("tests", "completed", "timed_out")}, "tests failed"},
		"passed and failed":     {[]model.Check{run("tests", "completed", "success"), run("tests", "completed", "failure")}, "tests failed"},
		"cancelled then passed": {[]model.Check{run("tests", "completed", "cancelled"), run("tests", "completed", "success")}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			l := line("bc")
			l.Commits[1].Checks = tc.have
			a := Judge(facts(l, verdict("b", true, 1), verdict("c", true, 1)))
			if tc.says == "" {
				want(t, a, "c", "", "")
				assert.Nil(t, a.Checks)
				return
			}
			want(t, a, "b", "", "")
			require.NotNil(t, a.Checks)
			assert.Equal(t, "c", a.Checks.Commit.Title)
			assert.Equal(t, tc.says, a.Checks.Detail)
		})
	}
	f := facts(line("b"), verdict("b", true, 1))
	f.Checks = nil
	a := Judge(f)
	want(t, a, "", "", "")
	assert.Contains(t, a.Checks.Detail, "does not say which checks")
}

func TestJudge_NoTaskNeedsApproval(t *testing.T) {
	l := line("bc")
	l.Commits[0].Keys = nil
	f := facts(l, verdict("c", true, 1))
	want(t, Judge(f), "", "b", ReasonNoTask)
	f.Marks = []model.Mark{{Kind: model.KindApproval, SHA: sha("b"), At: at(2)}}
	want(t, Judge(f), "c", "", "")
}

func TestJudge_ApprovalAndBack(t *testing.T) {
	f := facts(line("b"))
	f.Marks = []model.Mark{{Kind: model.KindApproval, SHA: sha("b"), At: at(5)}}
	want(t, Judge(f), "b", "", "")
	f.Verdicts = []Verdict{verdict("b", false, 4)}
	want(t, Judge(f), "b", "", "")
	f.Verdicts = []Verdict{verdict("b", false, 6)}
	want(t, Judge(f), "b", "", "") // a person decided to ship it
	f.Marks[0].ByType = actor.TypeAgent
	want(t, Judge(f), "", "b", ReasonBack) // nobody approved it after this review
}

func TestJudge_Hold(t *testing.T) {
	f := facts(line("bc"), verdict("b", true, 1), verdict("c", true, 1))
	f.Marks = []model.Mark{
		{Kind: model.KindHold, SHA: sha("c"), Reason: "count the rows first", At: at(2)},
		{Kind: model.KindApproval, SHA: sha("c"), At: at(3)},
	}
	a := Judge(f)
	want(t, a, "b", "c", ReasonHold)
	assert.Equal(t, "count the rows first", a.Blocked.Detail)
	over := at(4)
	f.Marks[0].ClearedAt = &over
	want(t, Judge(f), "c", "", "")
}

func TestJudge_SquashMerge(t *testing.T) {
	l := line("b")
	l.Commits[0].Keys = nil // the title names no task, the pull request does
	head := "1234567" + strings.Repeat("0", 33)
	f := facts(l, Verdict{TaskKey: "DEMO-9", SHA: "1234567", OK: true, At: at(1)})
	f.Merges = []Merge{{TaskKey: "DEMO-9", SHA: sha("b"), Head: head}}
	want(t, Judge(f), "b", "", "")
	f.Merges[0].Head = sha("9") // pushed after the review
	want(t, Judge(f), "", "b", ReasonNoReview)
	f.Merges[0].Head = "" // recorded before heads were kept
	want(t, Judge(f), "", "b", ReasonNoReview)
}

func TestJudge_NoAnswer(t *testing.T) {
	for says, l := range map[string]*model.Line{
		"not known yet":    {},
		"being read":       {Production: sha("1"), Base: sha("0")},
		"is not on main":   {Production: sha("1"), Base: sha("1"), Branch: "main", OffBranch: true},
		"too many commits": {Production: sha("1"), Base: sha("1"), Total: model.MaxCommits + 1},
	} {
		a := Judge(&Facts{Line: l, Checks: []string{"tests"}})
		assert.Nil(t, a.Candidate, says)
		assert.False(t, a.UpToDate, says)
		require.NotNil(t, a.Blocked, says)
		assert.Contains(t, a.Blocked.Detail, says)
	}
	assert.NotNil(t, Judge(&Facts{}).Blocked, "no line stored at all")
	assert.True(t, Judge(facts(&model.Line{Production: sha("1"), Base: sha("1")})).UpToDate)
}

// A reviewer that named an older commit stops the task all the same.
func TestJudge_BackAtACommitOfAnotherTask(t *testing.T) {
	backAtB := Verdict{TaskKey: "DEMO-C", SHA: sha("b"), At: at(3)}
	want(t, Judge(facts(line("bc"), verdict("b", true, 1), verdict("c", true, 2), backAtB)), "b", "c", ReasonBack)
}

// Main was merged into f and pushed as main: f is on the first-parent line, but
// main never was f, and f lacks the held commit.
func TestJudge_OnlyAHeadOfTheBranchShips(t *testing.T) {
	l := line("bc")
	l.Heads = []string{sha("c")}
	want(t, Judge(facts(l, verdict("b", true, 1))), "", "c", ReasonNoReview)
	want(t, Judge(facts(l, verdict("b", true, 1), verdict("c", true, 1))), "c", "", "")
}

// Refused, fixed, accepted, and then one more commit: nobody looked at that one.
func TestJudge_ACommitAfterTheAcceptedFixIsNotReviewed(t *testing.T) {
	l := line("bcd")
	for i := range l.Commits {
		l.Commits[i].Keys = []string{"DEMO-B"}
	}
	back, ok := verdict("b", false, 1), Verdict{TaskKey: "DEMO-B", SHA: sha("c"), OK: true, At: at(2)}
	want(t, Judge(facts(l, back, ok)), "c", "d", ReasonNoReview)
}

func TestJudge_ASecondRunThatStillGoesIsNotGreen(t *testing.T) {
	l := line("b")
	l.Commits[0].Checks = append(green(), model.Check{Name: "tests", Status: "in_progress"})
	a := Judge(facts(l, verdict("b", true, 1)))
	want(t, a, "", "", "")
	assert.Equal(t, "tests has not finished", a.Checks.Detail)
}
