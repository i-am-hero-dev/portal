package service

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// earlierBack is the back a review of sha follows up on. The same commit again
// has no new diff to judge, so it is read as a whole.
func earlierBack(t *taskmodel.Task, comments []*taskmodel.Comment, sha string) *model.EarlierBack {
	r := taskmodel.LastCodexBack(comments)
	if r == nil || strings.HasPrefix(r.SHA, sha) || strings.HasPrefix(sha, r.SHA) {
		return nil
	}
	out := &model.EarlierBack{SHA: r.SHA, Points: make([]string, 0, len(r.Points)), Checked: r.Checked, Commits: reportedCommits(comments)}
	for _, p := range r.Points {
		out.Points = append(out.Points, pointLine(p)+scenarioOf(t, &p))
	}
	out.Points = append(out.Points, othersSince(t, comments, r)...)
	return out
}

// backAt is when the review started that gave the back in force, or its verdict when no
// start was stored; zero without a back. A back of Codex that still counts goes before a
// later one of another reviewer: the next review gets the points of both, and an edit
// between them is news for the first ones.
func backAt(comments []*taskmodel.Comment) time.Time {
	c := taskmodel.LastBack(comments)
	if r := taskmodel.LastCodexBack(comments); r != nil {
		c = comments[slices.IndexFunc(comments, func(c *taskmodel.Comment) bool { return c.Review == r })]
	}
	if c == nil {
		return time.Time{}
	}
	if c.Review.StartedAt.IsZero() {
		return c.CreatedAt
	}
	return c.Review.StartedAt
}

// maxOlderPoints are the newest ones that a review quotes of the backs before the last.
const maxOlderPoints = 40

// olderPoints are the findings of the backs before the one that a review follows up on.
// They were judged since, but a new case of the same invariant still belongs to one.
func olderPoints(comments []*taskmodel.Comment, key string) string {
	last := taskmodel.LastCodexBack(comments)
	if last == nil {
		return ""
	}
	var points []string
	for _, c := range comments {
		r := c.Review
		if r == last {
			break
		}
		if r == nil || r.Verdict != taskmodel.ReviewBack || r.Late || c.DeletedAt != nil || c.MergedFrom != "" {
			continue
		}
		for _, p := range r.Points {
			points = append(points, "> at commit "+r.ShortSHA()+": "+pointLine(p)+"\n")
		}
	}
	if len(points) == 0 {
		return ""
	}
	head := "\nPoints of older reviews, the oldest first\n"
	if more := len(points) - maxOlderPoints; more > 0 {
		points = points[more:]
		head += fmt.Sprintf("Older points that are left out: %d. They are in the reviews among the comments:\n"+
			`get_task {"task_key":%q,"comments":true,"comments_limit":5}`+", then again with comments_before = the id of the last comment.\n", more, key)
	}
	return head + strings.Join(points, "")
}

// reportedCommits are those of all hand-overs: a review between two of them may
// have ended without a verdict. The runner leaves out what was reviewed before.
func reportedCommits(comments []*taskmodel.Comment) []string {
	var out []string
	for _, c := range comments {
		if c.Report == nil || c.DeletedAt != nil {
			continue
		}
		for _, cm := range c.Report.Commits {
			if sha := strings.ToLower(cm.SHA); !slices.Contains(out, sha) {
				out = append(out, sha)
			}
		}
	}
	return out
}

// othersSince are the points of the backs that another model gave after the back r
// of Codex: its reviewer is told to read no other verdict.
func othersSince(t *taskmodel.Task, comments []*taskmodel.Comment, r *taskmodel.Review) []string {
	var out []string
	after := false
	for _, c := range comments {
		switch {
		case c.Review == r:
			after = true
		case after && c.Review != nil && c.Review.Verdict == taskmodel.ReviewBack && !c.Review.Late && c.DeletedAt == nil && c.MergedFrom == "":
			for _, p := range c.Review.Points {
				out = append(out, pointLine(p)+scenarioOf(t, &p)+" (of a later review, at commit "+c.Review.ShortSHA()+")")
			}
		}
	}
	return out
}

// pointLine is a finding on one line.
func pointLine(p taskmodel.ReviewPoint) string {
	line := "[" + p.Severity + "] "
	if p.Where != "" {
		line += p.Where + ": "
	}
	line += p.What
	if p.Reached != "" {
		line += " (reached: " + p.Reached + ")"
	}
	if p.Fix != "" {
		line += " -> " + p.Fix
	}
	return strings.Join(strings.Fields(line), " ")
}

// scenarioOf says which scenario shows the finding: the next review checks its test
// first. The task may change while that review waits in the queue, so the text goes with
// the id, and alone when t does not have the scenario as the reviewer saw it.
func scenarioOf(t *taskmodel.Task, p *taskmodel.ReviewPoint) string {
	if p.Scenario == "" {
		return ""
	}
	text := strings.Join(strings.Fields(p.Scenario), " ")
	if id := t.ScenarioWithText(p.Scenario); id != "" {
		return " (its test, scenario " + id + ": " + text + ")"
	}
	return " (its test, not on the task as it was written: " + text + ")"
}
