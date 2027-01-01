package model

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// verdict is given by one session, so its ok answers its own back.
func verdict(v, sha string) *Comment {
	return &Comment{AuthorID: "t#codex-1", Review: &Review{Verdict: v, SHA: sha}}
}

func reported(shas ...string) *Comment {
	r := &Report{}
	for _, s := range shas {
		r.Commits = append(r.Commits, CommitRef{SHA: s})
	}
	return &Comment{Report: r}
}

func TestOKStands(t *testing.T) {
	const full = "a1b2c3d400000000000000000000000000000000"
	for _, tc := range []struct {
		name     string
		comments []*Comment
		want     bool
	}{
		{"nobody reviewed", []*Comment{reported("a1b2c3d4")}, false},
		{"ok", []*Comment{reported("a1b2c3d4"), verdict(ReviewOK, "")}, true},
		{"back after ok", []*Comment{verdict(ReviewOK, ""), verdict(ReviewBack, "")}, false},
		{"ok after back", []*Comment{verdict(ReviewBack, ""), verdict(ReviewOK, "")}, true},
		{"newer commit after ok", []*Comment{reported("a1b2c3d4"), verdict(ReviewOK, ""), reported("1111111")}, false},
		{"newer commit next to the old one", []*Comment{reported("a1b2c3d4"), verdict(ReviewOK, ""), reported("a1b2c3d4", "1111111")}, false},
		{"same commit reported again, longer", []*Comment{reported("a1b2c3d4"), verdict(ReviewOK, ""), reported(full)}, true},
		{"the reviewed commit reported late", []*Comment{verdict(ReviewOK, full), reported("a1b2c3d4")}, true},
		{"report without commits after ok", []*Comment{verdict(ReviewOK, ""), reported()}, true},
		{"reported while the review went on", []*Comment{reported("a1b2c3d4"), reported("1111111"), verdict(ReviewOK, full)}, false},
		{"the newest of two reports reviewed", []*Comment{reported("1111111"), reported("1111111", "a1b2c3d4"), verdict(ReviewOK, full)}, true},
		{"reviewed a commit no report named", []*Comment{reported("1111111"), verdict(ReviewOK, full)}, true},
		{"old plain text review", []*Comment{{Type: CommentReview, Body: "ok"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) { assert.Equal(t, tc.want, OKStands(tc.comments)) })
	}
}

func TestReviewWaitText(t *testing.T) {
	dep := func(keys ...string) []string { return keys }
	for want, w := range map[string]ReviewWait{
		"ok, waits for DEMO-12":                                                                {Tasks: dep("DEMO-12")},
		"ok, waits for you":                                                                    {Owner: true},
		"ok, waits for a production check":                                                     {Production: true},
		"ok, waits for DEMO-1 and DEMO-2":                                                      {Tasks: dep("DEMO-1", "DEMO-2")},
		"ok, waits for DEMO-1, DEMO-2 and 2 more":                                              {Tasks: dep("DEMO-1", "DEMO-2", "DEMO-3", "DEMO-4")},
		"ok, waits for DEMO-1, DEMO-2, 1 more, you and a production check":                     {Tasks: dep("DEMO-1", "DEMO-2", "DEMO-3"), Owner: true, Production: true},
		"ok, waits for the merge of #12 of acme/app and you":                                   {Pulls: []string{"#12 of acme/app"}, Owner: true},
		"ok, waits for the merge of #1 of a/b, the merge of #1 of a/c and 1 more pull request": {Pulls: []string{"#1 of a/b", "#1 of a/c", "#2 of a/b"}},
	} {
		assert.Equal(t, want, w.Text())
	}
}

func TestNewReviewWait(t *testing.T) {
	now := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	prod := Scenario{ID: "S1", Tag: "prod", Text: "@prod\nScenario: up\nThen GET https://example.com/\nAnd expect status 200", UpdatedAt: now}
	check := func(pass bool, at time.Time) []ProdCheck {
		return []ProdCheck{{ScenarioID: "S1", URL: "https://example.com/", Pass: pass, At: at}}
	}
	later := now.Add(time.Hour)
	for _, tc := range []struct {
		name string
		task Task
		want *ReviewWait
	}{
		{"nothing", Task{Scenarios: []Scenario{{ID: "S1", Tag: "test"}}}, nil},
		{"open question", Task{Questions: []Question{{ID: "Q1"}}}, &ReviewWait{Owner: true}},
		{"answered question", Task{Questions: []Question{{ID: "Q1", AnsweredAt: &now}}}, nil},
		{"question still being sorted", Task{Questions: []Question{{ID: "Q1", Triage: &QuestionTriage{State: TriagePending}}}}, nil},
		{"split offer", Task{Questions: []Question{{ID: "Q1", Ref: SplitRefPrefix + "1"}}}, nil},
		{"never checked", Task{Scenarios: []Scenario{prod}}, &ReviewWait{Production: true}},
		{"check failed", Task{Scenarios: []Scenario{prod}, ProdChecks: check(false, later)}, &ReviewWait{Production: true}},
		{"check passed", Task{Scenarios: []Scenario{prod}, ProdChecks: check(true, later)}, nil},
		{"check older than the text", Task{Scenarios: []Scenario{prod}, ProdChecks: check(true, now.Add(-time.Hour))}, &ReviewWait{Production: true}},
		{"accepted by the owner", Task{Scenarios: []Scenario{prod}, Verdicts: []ScenarioVerdict{{ID: "S1", Verdict: VerdictAccepted}}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) { assert.Equal(t, tc.want, NewReviewWait(&tc.task, nil, nil)) })
	}
	pulls := []string{"#12 of acme/app"}
	assert.Equal(t, &ReviewWait{Pulls: pulls}, NewReviewWait(&Task{}, nil, pulls))
}

func TestOKStandsOn(t *testing.T) {
	const head, web = "a1b2c3d400000000000000000000000000000000", "beef000000000000000000000000000000000000"
	void := &Comment{Review: &Review{Verdict: ReviewOK, SHA: head, ReviewerUnknown: true}}
	same := &Comment{Review: &Review{Verdict: ReviewOK, SHA: head, NoSecondOpinion: true}}
	lateBack := &Comment{Review: &Review{Verdict: ReviewBack, Late: true}}
	takesBack := func(sha string) *Comment { return &Comment{Review: &Review{Verdict: ReviewBack, TakesBack: sha}} }
	assert.True(t, OKStands([]*Comment{reported("1111111"), verdict(ReviewOK, ""), lateBack}))
	assert.True(t, OKStands([]*Comment{verdict(ReviewOK, web), verdict(ReviewOK, head), takesBack(web)}), "an ok on another commit")
	assert.False(t, OKStands([]*Comment{verdict(ReviewOK, head), takesBack(head[:8])}))
	assert.False(t, OKStands([]*Comment{verdict(ReviewOK, ""), takesBack(head)}), "the ok may be on that commit")
	for name, tc := range map[string]struct {
		comments []*Comment
		heads    []string
		want     bool
	}{
		"no pull request":                 {[]*Comment{reported("1111111"), verdict(ReviewOK, "")}, nil, true},
		"ok on the head":                  {[]*Comment{reported("1111111"), verdict(ReviewOK, head)}, []string{head}, true},
		"ok on the head, written short":   {[]*Comment{verdict(ReviewOK, head[:8])}, []string{head}, false},
		"pushed after the ok":             {[]*Comment{reported("1111111"), verdict(ReviewOK, "1111111")}, []string{head}, false},
		"ok that names no commit":         {[]*Comment{verdict(ReviewOK, "")}, []string{head}, false},
		"back after the ok":               {[]*Comment{verdict(ReviewOK, head), verdict(ReviewBack, head)}, []string{head}, false},
		"a late back after the ok":        {[]*Comment{verdict(ReviewOK, head), lateBack}, []string{head}, true},
		"ok that does not count":          {[]*Comment{void}, []string{head}, false},
		"it takes no earlier ok away":     {[]*Comment{verdict(ReviewOK, head), void}, []string{head}, true},
		"ok of the author's model":        {[]*Comment{same}, []string{head}, false},
		"then one of another model":       {[]*Comment{same, verdict(ReviewOK, head)}, []string{head}, true},
		"only one of two pull requests":   {[]*Comment{verdict(ReviewOK, head)}, []string{head, web}, false},
		"both, each with an ok":           {[]*Comment{verdict(ReviewOK, head), verdict(ReviewOK, web)}, []string{head, web}, true},
		"a back on the other one between": {[]*Comment{verdict(ReviewOK, head), verdict(ReviewBack, web), verdict(ReviewOK, web)}, []string{head, web}, true},
		"a back on the other one":         {[]*Comment{verdict(ReviewOK, head), verdict(ReviewOK, web), verdict(ReviewBack, web)}, []string{head, web}, false},
		"a back on an earlier commit":     {[]*Comment{verdict(ReviewOK, head), verdict(ReviewBack, "1111111")}, []string{head}, true},
		"a back that names no commit":     {[]*Comment{verdict(ReviewOK, head), verdict(ReviewOK, web), verdict(ReviewBack, "")}, []string{head, web}, false},
		"the ok on it is taken back":      {[]*Comment{verdict(ReviewOK, head), takesBack(head[:8])}, []string{head}, false},
		"another ok is taken back":        {[]*Comment{verdict(ReviewOK, web), verdict(ReviewOK, head), takesBack(web)}, []string{head}, true},
		"an old commit reported late on":  {[]*Comment{verdict(ReviewOK, head), reported("1111111")}, []string{head}, true},
	} {
		assert.Equal(t, tc.want, OKStandsOn(tc.comments, tc.heads), name)
	}
}

func TestReview_TakenBackOn(t *testing.T) {
	head := strings.Repeat("ab", 20)
	for name, c := range map[string]struct {
		r    Review
		want bool
	}{
		"an ok on the commit":               {Review{Verdict: ReviewOK, SHA: head}, true},
		"an ok on it, by a short hash":      {Review{Verdict: ReviewOK, SHA: head[:8]}, true},
		"an ok on another commit":           {Review{Verdict: ReviewOK, SHA: strings.Repeat("cd", 20)}, false},
		"an ok that names no commit":        {Review{Verdict: ReviewOK}, true},
		"a back on the commit is no ok yet": {Review{Verdict: ReviewBack, SHA: head}, false},
	} {
		assert.Equal(t, c.want, c.r.TakenBackOn(head), name)
	}
}
