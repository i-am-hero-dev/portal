package model

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// What the task holds when it is read again from its comments, oldest first.
func TestAnswersOf(t *testing.T) {
	x, y := strings.Repeat("a", 40), strings.Repeat("b", 40)
	report := func(sha string, results ...ScenarioResult) *Comment {
		return &Comment{Type: CommentReport, Report: &Report{Commits: []CommitRef{{SHA: sha}}, Scenarios: results}}
	}
	review := func(sha string) *Comment {
		return &Comment{Type: CommentReview, Review: &Review{Verdict: ReviewOK, SHA: sha, Answers: []ScenarioResult{{ID: "S1", Result: "pass", By: "bot"}}}}
	}
	change := func(c *Comment, f func(c *Comment)) *Comment { f(c); return c }
	link := func(repo string, c *Comment) *Comment {
		for i := range c.Report.Commits {
			c.Report.Commits[i].URL = "https://github.com/" + repo + "/commit/" + c.Report.Commits[i].SHA
		}
		return c
	}
	also := func(sha string, c *Comment) *Comment {
		c.Report.Commits = append(c.Report.Commits, CommitRef{SHA: sha})
		return c
	}
	noCommit := func(c *Comment) *Comment { c.Report.Commits = nil; return c }
	repos := map[string]string{strings.Repeat("c", 40): "acme/app", strings.Repeat("d", 40): "acme/site"}
	c, d := strings.Repeat("c", 40), strings.Repeat("d", 40)
	open1, done2 := ScenarioResult{ID: "S1", Result: "not_run"}, ScenarioResult{ID: "S2", Result: "pass"}
	at := func(minute int) time.Time { return time.Date(2026, 1, 2, 3, minute, 0, 0, time.UTC) }
	started := func(minute int, c *Comment) *Comment { c.Review.StartedAt = at(minute); return c }
	when := func(minute int, c *Comment) *Comment { c.CreatedAt = at(minute); return c }
	fail1 := ScenarioResult{ID: "S1", Result: "fail"}
	only2 := func(sha string) *Comment {
		return change(review(sha), func(c *Comment) { c.Review.Answers = []ScenarioResult{done2} })
	}
	for name, c := range map[string]struct {
		comments []*Comment
		want     string // the result of S1
		gone     []*Comment
		starts   map[string]time.Time
	}{
		"the report of a replaced commit is deleted":     {comments: []*Comment{report(y, fail1, done2), review(x), only2(y)}, want: "fail", gone: []*Comment{when(0, report(x, open1))}},
		"the replaced commit was only pushed":            {comments: []*Comment{when(5, report(y, fail1, done2)), when(9, started(3, review(x)))}, want: "fail"},
		"its review started in the same millisecond":     {comments: []*Comment{when(5, report(y, fail1, done2)), when(9, started(5, review(x)))}, want: "fail"},
		"its review started after the report":            {comments: []*Comment{when(5, report(y, open1, done2)), when(9, started(6, review(x)))}, want: "pass"},
		"pushed, then reported with an older commit":     {comments: []*Comment{when(5, also(y, report(x, open1, done2))), when(9, started(3, review(x)))}, want: "pass"},
		"pushed, replaced, then reported again":          {comments: []*Comment{when(5, report(y)), when(6, report(x, open1, done2)), when(9, started(3, review(x)))}, want: "pass"},
		"the two reports in one millisecond":             {comments: []*Comment{when(5, report(y)), when(5, report(x, open1, done2)), when(9, started(3, review(x)))}, want: "not_run"},
		"a second review of a pushed and replaced one":   {comments: []*Comment{when(2, started(1, only2(x))), when(5, report(y, fail1, done2)), when(9, started(7, review(x)))}, want: "fail"},
		"a first review of a pushed one gave no verdict": {comments: []*Comment{when(5, report(y, fail1, done2)), when(9, started(7, review(x)))}, want: "fail", starts: map[string]time.Time{x: at(3)}},
		"the same, and the ok does not know its start":   {comments: []*Comment{when(5, report(y, fail1, done2)), when(9, review(x))}, want: "fail", starts: map[string]time.Time{x: at(3), y: at(6)}},
		"the first review started after the report":      {comments: []*Comment{when(5, report(y, open1, done2)), when(9, started(7, review(x)))}, want: "pass", starts: map[string]time.Time{x: at(6), y: at(3)}},
		"a deleted report replaces nothing":              {comments: []*Comment{when(1, report(x, open1, done2)), when(9, review(x))}, want: "pass", gone: []*Comment{when(5, report(y))}},
		"a deleted report does not bring it back":        {comments: []*Comment{when(1, report(x, done2)), when(3, report(y, fail1, done2)), when(9, review(x))}, want: "fail", gone: []*Comment{when(5, report(x))}},
		"a deleted first one and a newer commit beside":  {comments: []*Comment{when(3, also(y, report(x, fail1, done2))), when(9, review(x))}, want: "fail", gone: []*Comment{when(1, report(x))}},
		"another repo, its link in an earlier report":    {comments: []*Comment{link("acme/app", report(x)), link("acme/site", report(y)), report(y, open1, done2), review(x)}, want: "pass"},
		"the same, the last report has a short id":       {comments: []*Comment{link("acme/app", report(x)), link("acme/site", report(y)), report(y[:7], open1, done2), review(x)}, want: "pass"},
		"the same, the link is on the short id":          {comments: []*Comment{link("acme/app", report(x)), link("acme/site", report(y[:7])), report(y, open1, done2), review(x)}, want: "pass"},
		"the link of the other one is in a deleted one":  {comments: []*Comment{when(1, link("acme/app", report(x))), when(3, report(y, open1, done2)), when(9, review(x))}, want: "pass", gone: []*Comment{when(2, link("acme/site", report(y)))}},
		"a short id of commits in two repos":             {comments: []*Comment{link("acme/app", report(x)), link("acme/site", report(y)), link("acme/app", report(y[:39]+"c")), report(y[:7], open1, done2), review(x)}, want: "not_run"},
		"an ok after the report":                         {comments: []*Comment{report(x, open1, done2), review(x)}, want: "pass"},
		"no report has answers":                          {comments: []*Comment{review(x)}, want: "pass"},
		"a report after the ok wins":                     {comments: []*Comment{report(x, done2), review(x), report(x, open1, done2)}, want: "not_run"},
		"the ok on replaced work":                        {comments: []*Comment{report(x, done2), report(y, open1, done2), review(x)}, want: "not_run"},
		"the ok on a push nobody reported":               {comments: []*Comment{report(x, open1, done2), review(y)}, want: "pass"},
		"newer work without answers":                     {comments: []*Comment{report(x, open1, done2), report(y), review(x)}, want: "not_run"},
		"then a report without commits":                  {comments: []*Comment{report(x, done2), report(y, open1, done2), noCommit(report("", open1, done2)), review(x)}, want: "not_run"},
		"newer work after the ok":                        {comments: []*Comment{report(x, open1, done2), review(x), report(y)}, want: "pass"},
		"back to the first commit":                       {comments: []*Comment{report(x, open1, done2), report(y), report(x[:7]), review(x)}, want: "pass"},
		"a report that names both":                       {comments: []*Comment{report(x, open1, done2), also(y, report(x)), review(x)}, want: "not_run"},
		"handed over together":                           {comments: []*Comment{also(y, report(x, open1, done2)), review(x)}, want: "pass"},
		"with the one it replaced":                       {comments: []*Comment{report(y), also(y, report(x, open1, done2)), also(y, report(x)), review(x)}, want: "pass"},
		"another repo by its link":                       {comments: []*Comment{link("acme/app", report(x, done2)), link("acme/site", report(y, open1, done2)), review(x)}, want: "pass"},
		"the same repo by its link":                      {comments: []*Comment{link("acme/app", report(x, done2)), link("Acme/App", report(y, open1, done2)), review(x)}, want: "not_run"},
		"one repo is not known":                          {comments: []*Comment{link("acme/app", report(x, done2)), report(y, open1, done2), review(x)}, want: "not_run"},
		"another repo by the record":                     {comments: []*Comment{report(c, done2), report(d[:8], open1, done2), review(c)}, want: "pass"},
		"newer work merged from elsewhere":               {comments: []*Comment{report(x, open1, done2), change(report(y, done2), func(c *Comment) { c.MergedFrom = "DEMO-9" }), review(x)}, want: "pass"},
		"a back on it later":                             {comments: []*Comment{report(x, open1, done2), review(x), change(review(x), func(c *Comment) { c.Review.Verdict = ReviewBack })}, want: "not_run"},
		"the ok was taken back":                          {comments: []*Comment{report(x, open1, done2), review(x), change(review(""), func(c *Comment) { c.Review = &Review{Verdict: ReviewBack, Late: true, TakesBack: x} })}, want: "not_run"},
		"a back on another commit":                       {comments: []*Comment{report(x, open1, done2), review(x), change(review(y), func(c *Comment) { c.Review.Verdict = ReviewBack })}, want: "pass"},
		"a new ok after the back":                        {comments: []*Comment{report(x, open1, done2), change(review(x), func(c *Comment) { c.Review.Verdict = ReviewBack }), review(x)}, want: "pass"},
		"a back":                                         {comments: []*Comment{report(x, open1), change(review(x), func(c *Comment) { c.Review.Verdict = ReviewBack })}, want: "not_run"},
		"a late one":                                     {comments: []*Comment{report(x, open1), change(review(x), func(c *Comment) { c.Review.Late = true })}, want: "not_run"},
		"nobody knows whose":                             {comments: []*Comment{report(x, open1), change(review(x), func(c *Comment) { c.Review.ReviewerUnknown = true })}, want: "not_run"},
		"of a replaced review":                           {comments: []*Comment{report(x, open1), review("")}, want: "not_run"},
		"merged from another task":                       {comments: []*Comment{report(x, open1), change(review(x), func(c *Comment) { c.MergedFrom = "DEMO-9" })}, want: "not_run"},
	} {
		t.Run(name, func(t *testing.T) {
			for i, said := range c.comments {
				if said.CreatedAt.IsZero() {
					said.CreatedAt = at(i + 1)
				}
			}
			answers, _ := AnswersOf(c.comments, &WorkHistory{Gone: c.gone, Repos: repos, Starts: c.starts})
			got := map[string]string{}
			for _, a := range answers {
				got[a.ID] = a.Result
			}
			assert.Equal(t, c.want, got["S1"])
			if r := LatestAnswered(c.comments); r != nil && len(r.Report.Scenarios) == 2 {
				assert.Equal(t, "pass", got["S2"], "the answer of the report stays")
			}
		})
	}
}

// The ids of two comments of one millisecond, in either order, decide nothing.
func TestAnswersOf_InOneMillisecond(t *testing.T) {
	x, y := strings.Repeat("a", 40), strings.Repeat("b", 40)
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	report := func(minute int, sha string, results ...ScenarioResult) *Comment {
		return &Comment{Type: CommentReport, CreatedAt: at.Add(time.Duration(minute) * time.Minute), Report: &Report{Commits: []CommitRef{{SHA: sha}}, Scenarios: results}}
	}
	review := func(verdict string) *Comment {
		return &Comment{Type: CommentReview, CreatedAt: at, Review: &Review{Verdict: verdict, SHA: x, Answers: []ScenarioResult{{ID: "S1", Result: "pass"}}}}
	}
	fail := ScenarioResult{ID: "S1", Result: "fail"}
	for name, c := range map[string]struct {
		before []*Comment
		tied   [2]*Comment
		want   string
	}{
		"an answered report of the same commit": {tied: [2]*Comment{report(0, x, fail), review(ReviewOK)}, want: "fail"},
		"newer work without answers":            {before: []*Comment{report(-1, x, fail)}, tied: [2]*Comment{report(0, y), review(ReviewOK)}, want: "fail"},
		"a report without answers":              {before: []*Comment{report(-1, x, fail)}, tied: [2]*Comment{report(0, x), review(ReviewOK)}, want: "pass"},
		"a back":                                {before: []*Comment{report(-1, x, fail)}, tied: [2]*Comment{review(ReviewBack), review(ReviewOK)}, want: "fail"},
	} {
		for order, ids := range map[string][2]byte{"first": {1, 2}, "second": {2, 1}} {
			t.Run(name+" has the "+order+" id", func(t *testing.T) {
				c.tied[0].ID[0], c.tied[1].ID[0] = ids[0], ids[1]
				all := append(slices.Clone(c.before), c.tied[:]...)
				SortComments(all)
				answers, _ := AnswersOf(all, &WorkHistory{})
				assert.Len(t, answers, 1)
				assert.Equal(t, c.want, answers[0].Result)
			})
		}
	}
}

func TestTask_CommitStarts(t *testing.T) {
	made := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	kept := made.Add(300 * time.Millisecond)
	task := &Task{
		ReviewStarts: map[string]time.Time{"aa": kept},
		StartedReviews: []StartedReview{
			{ID: bson.NewObjectIDFromTimestamp(made), SHA: "aa"},
			{ID: bson.NewObjectIDFromTimestamp(made.Add(time.Hour)), SHA: "aa"},
			{ID: bson.NewObjectIDFromTimestamp(made), SHA: "bb"},
			{ID: bson.NewObjectIDFromTimestamp(made.Add(time.Hour)), SHA: "bb"},
			{ID: bson.NewObjectIDFromTimestamp(made), SHA: "cc", At: made.Add(2 * time.Hour)}, // waited for its seat
		},
	}
	task.ReviewStarts["cc"] = made.Add(2 * time.Hour)
	assert.Equal(t, map[string]time.Time{"aa": kept, "bb": made.Add(999 * time.Millisecond), "cc": made.Add(2 * time.Hour)}, task.CommitStarts(), "the exact time, else the second of the first id")
	assert.Len(t, task.ReviewStarts, 2, "the task is not changed")
	assert.Empty(t, (&Task{}).CommitStarts())
}
