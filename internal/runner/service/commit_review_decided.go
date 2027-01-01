package service

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// What a review quotes of the comments that people wrote: the newest ones, each up
// to this many characters.
const (
	maxSaidComments = 10
	maxSaidChars    = 2000
	maxClosedChecks = 3 // of the tasks that check it; the open ones are all named
)

// decidedText is what bounds a review beside the decisions of two models: the
// owner's answers, what people wrote on the task, the scenarios that were taken out
// of it and the tasks that check it later. A review of a fix does not read the comments. It is the first section
// of the task data and always there, so that no text of the task can pass for it.
func (s *CommitReviews) decidedText(ctx context.Context, t *taskmodel.Task, comments []*taskmodel.Comment) string {
	head, tail := s.decidedParts(ctx, t, comments)
	return head + removedText(t) + tail
}

// decidedParts are decidedText without the scenarios taken out: a review that waits in
// the queue puts those in from the task as the lease reads it, beside its scenarios.
func (s *CommitReviews) decidedParts(ctx context.Context, t *taskmodel.Task, comments []*taskmodel.Comment) (head, tail string) {
	var b strings.Builder
	b.WriteString("Decided by the owner: answers, then comments, each the oldest first\n")
	n := b.Len()
	answers := slices.DeleteFunc(slices.Clone(t.Questions), func(q taskmodel.Question) bool {
		byOwner := q.AnsweredWith == taskmodel.AnswerOwn || q.AnsweredWith == taskmodel.AnswerRecommended || q.AnsweredWith == taskmodel.AnswerChat
		return !byOwner || q.AnsweredAt == nil
	})
	slices.SortStableFunc(answers, func(a, b taskmodel.Question) int { return a.AnsweredAt.Compare(*b.AnsweredAt) })
	for i := range answers {
		q := &answers[i]
		how := ""
		if q.AnsweredWith == taskmodel.AnswerChat {
			how = " in a chat, written down by an agent"
		}
		if by := t.ReplacedBy(q); by != "" {
			how += ", no longer in force since the answer to " + by
		}
		fmt.Fprintf(&b, "Question %s, answered %s%s:\n%sAnswer:\n%s", q.ID, stamp(*q.AnsweredAt), how, quoted(q.Text), quoted(q.Answer))
	}
	said := slices.DeleteFunc(slices.Clone(comments), func(c *taskmodel.Comment) bool {
		return !c.ByPerson() || c.DeletedAt != nil || c.MergedFrom != "" || c.Report != nil || c.Review != nil
	})
	more := max(0, len(said)-maxSaidComments)
	said = said[more:]
	isLong := func(c *taskmodel.Comment) bool { return utf8.RuneCountInString(c.Body) > maxSaidChars }
	if more > 0 || slices.ContainsFunc(said, isLong) {
		fmt.Fprintf(&b, "Older comments of people that are left out: %d. One marked [cut] is longer. Before you judge, read them whole with the iamhero tool:\n"+
			`get_task {"task_key":%q,"comments":true,"comments_by":"people","comments_limit":5}`+"\n"+
			"While the answer has comments_older, call it again with comments_before = the id of its last comment.\n", more, t.Key)
	}
	for _, c := range said {
		text, cut := c.Body, ""
		if isLong(c) {
			text, cut = string([]rune(text)[:maxSaidChars]), " [cut]"
		}
		fmt.Fprintf(&b, "Comment %s by %s, a person, %s%s:\n%s", c.ID.Hex(), oneLineName(c.AuthorName), stamp(c.CreatedAt), cut, quoted(text))
	}
	if b.Len() == n {
		b.WriteString("No answers or comments.\n")
	}
	return b.String(), s.checkedLater(ctx, t) + olderPoints(comments, t.Key) + descriptionLine
}

// freshContext is decidedText, and keeps its parts on job so that the text can be
// built again from the task at the lease (Runs.freshCommitReview).
func (s *CommitReviews) freshContext(ctx context.Context, t *taskmodel.Task, comments []*taskmodel.Comment, job *model.CommitReview) string {
	job.Fresh = true
	job.Context, job.Tail = s.decidedParts(ctx, t, comments)
	return job.Context + removedText(t) + job.Tail
}

// removedText names the scenarios that were taken out of t, and who did it.
func removedText(t *taskmodel.Task) string {
	var b strings.Builder
	for _, ch := range takenOut(t) {
		by := "a person"
		if ch.By != historyPerson {
			by = "the agent " + oneLineName(ch.By)
		}
		fmt.Fprintf(&b, "\nScenario %s was taken out of the task by %s, %s:\n%s", ch.ID, by, stamp(ch.At), quoted(ch.Before))
	}
	return b.String()
}

// historyPerson is how the history of scenarios names every person.
const historyPerson = "you"

// checkedLater names the tasks that check this one, by key and time only: the token of
// the session may not read other tasks.
func (s *CommitReviews) checkedLater(ctx context.Context, t *taskmodel.Task) string {
	const head = "\nChecked later by\n"
	if s.Checks == nil {
		return head + "Not known here.\n"
	}
	list, err := s.Checks(ctx, t.ID, maxClosedChecks)
	if err != nil { // the review can go on without them
		logctx.L(ctx, s.Log).Warn("load the tasks that check a reviewed one", zap.String("task", t.Key), zap.Error(err))
		return head + "Could not be read.\n"
	}
	if len(list) == 0 {
		return head + "No task.\n"
	}
	var b strings.Builder
	b.WriteString(head)
	for _, c := range list {
		b.WriteString(c.Key + ", " + c.Status)
		if c.DeferUntil != nil {
			b.WriteString(", can start " + stamp(*c.DeferUntil))
		}
		if c.DueAt != nil {
			b.WriteString(", due " + stamp(*c.DueAt))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// takenOut are the removals of scenarios that the task does not have now, but for a
// decision that a newer answer replaced: the answers say that. An id is
// never used again.
func takenOut(t *taskmodel.Task) []taskmodel.ScenarioChange {
	return slices.DeleteFunc(slices.Clone(t.ScenarioHistory), func(ch taskmodel.ScenarioChange) bool {
		return ch.Action != taskmodel.ScenarioRemoved || ch.Question != "" || slices.ContainsFunc(t.Scenarios, func(s taskmodel.Scenario) bool { return s.ID == ch.ID })
	})
}

func stamp(at time.Time) string { return at.UTC().Format(time.RFC3339) }

func oneLineName(s string) string { return cmp.Or(strings.Join(strings.Fields(s), " "), "somebody") }

// quoted marks every line, so that no text in it can pass for a heading.
func quoted(text string) string {
	var b strings.Builder
	for line := range strings.Lines(strings.TrimSpace(text)) {
		b.WriteString("> " + strings.TrimRight(line, "\r\n") + "\n")
	}
	return b.String()
}
