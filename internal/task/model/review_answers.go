package model

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
)

// CheckReviewAnswers validates what a reviewer answered in a verdict. Only @manual
// scenarios: tests answer for themselves, and iamhero checks production itself.
func CheckReviewAnswers(rs []ScenarioResult, scenarios []Scenario) error {
	for i := range rs {
		id := rs[i].ID
		for j := range scenarios {
			if sc := &scenarios[j]; sc.ID == id && sc.Tag != "manual" {
				return fmt.Errorf("%s is a @%s scenario: a reviewer answers @manual ones only, leave it out", id, sc.Tag)
			}
		}
		if isPlaceholder(rs[i].Evidence) {
			return fmt.Errorf("%s: evidence is what you read and where, not %q", id, rs[i].Evidence)
		}
	}
	return CheckScenarioResults(rs, scenarios)
}

// LatestAnswered returns the newest report of this task that answers scenarios, or nil.
// comments are oldest first.
func LatestAnswered(comments []*Comment) *Comment {
	for _, c := range slices.Backward(comments) {
		if c.Type == CommentReport && c.Report != nil && len(c.Report.Scenarios) > 0 && c.MergedFrom == "" {
			return c
		}
	}
	return nil
}

// AnswersOf derives what the task shows from its comments, oldest first: the answers of
// the newest report that has some, and over them those of the oks after it. from are the
// comments that gave them. An ok gives its answers only when it counts, and when nothing
// handed over before it had replaced its commit, until a back on that commit comes.
// Of two comments in one millisecond the id says nothing: an answered report wins over an
// ok, any report counts as before it, and a back as after it. Two of one kind keep the order of comments.
func AnswersOf(comments []*Comment, h *WorkHistory) (answers []ScenarioResult, from []*Comment) {
	comments = slices.Clone(comments)
	slices.SortStableFunc(comments, func(a, b *Comment) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), a.rankInTie()-b.rankInTie())
	})
	report := LatestAnswered(comments)
	if report != nil {
		answers, from = report.Report.Scenarios, []*Comment{report}
	}
	handOver := NewestHandOverComment(comments)
	var oks []*Comment
	for i, c := range comments {
		if report != nil && !c.CreatedAt.After(report.CreatedAt) {
			continue
		}
		switch r := c.Review; {
		case r == nil || c.MergedFrom != "":
		case r.Verdict == ReviewBack && r.countsAtCommit():
			oks = slices.DeleteFunc(oks, func(ok *Comment) bool { return hasCommit([]string{ok.Review.SHA}, cmp.Or(r.SHA, r.TakesBack)) })
		case r.SHA != "" && r.Accepts() && len(r.Answers) > 0 && !replacedWork(c, comments[:i], h):
			oks = append(oks, c)
		case r.ofReport() && r.Accepts() && len(r.Answers) > 0 && handOver != nil && r.Report == handOver.ID:
			oks = append(oks, c)
		}
	}
	for _, ok := range oks {
		answers = MergeAnswers(answers, ok.Review.Answers)
	}
	return answers, append(from, oks...)
}

// rankInTie orders the comments of one millisecond: reports, then reviews, then backs.
func (c *Comment) rankInTie() int {
	switch {
	case c.Review == nil:
		return 0
	case c.Review.Verdict == ReviewBack:
		return 2
	}
	return 1
}

// MergeAnswers replaces the answers to the scenarios that more answers, and keeps the others.
func MergeAnswers(answers, more []ScenarioResult) []ScenarioResult {
	out := make([]ScenarioResult, 0, len(answers)+len(more))
	for i := range answers {
		if !slices.ContainsFunc(more, func(a ScenarioResult) bool { return a.ID == answers[i].ID }) { //nolint:gocritic // a few answers
			out = append(out, answers[i])
		}
	}
	return append(out, more...)
}

// ChangedAnswers are the ids of the scenarios that the two lists answer differently.
func ChangedAnswers(was, now []ScenarioResult) []string {
	var out []string
	for _, pair := range [][2][]ScenarioResult{{was, now}, {now, was}} {
		for i := range pair[0] {
			a := &pair[0][i]
			if !slices.Contains(out, a.ID) && !slices.ContainsFunc(pair[1], func(b ScenarioResult) bool { return reflect.DeepEqual(*a, b) }) { //nolint:gocritic // a few answers
				out = append(out, a.ID)
			}
		}
	}
	return out
}
