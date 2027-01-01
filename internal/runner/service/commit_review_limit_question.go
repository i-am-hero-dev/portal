package service

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	taskmodel "iamhero.dev/internal/task/model"
)

// maxLimitPoints keeps the question short enough to read; blockers come first.
const maxLimitPoints = 20

// limitQuestion names the options and recommends one: to keep going only while an open
// blocker holds the limit (ReviewPoint.HoldsLimit), else the reviews would never end.
func limitQuestion(t *taskmodel.Task, comments, backs []*taskmodel.Comment, now time.Time) string {
	last := backs[len(backs)-1].Review
	points, filedTo := taskmodel.OpenOnWork(comments, last)
	at := "at commit " + last.ShortSHA()
	if last.SHA == "" {
		at = "on a report without a commit"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "The reviews sent this task back %d times in the last 24 hours, the last time %s. Accept it with follow-ups, or keep going?\n\n", len(backs), at)
	b.WriteString("- **Accept with follow-ups:** the open points below move to a follow-up task. One more review checks that nothing else is open; a regression that moves is posted without its Regression: label.\n")
	b.WriteString("- **Keep going:** the author fixes the points below, then one more review reads the fix.\n")
	fmt.Fprintf(&b, "\nNew scenarios that the reviews added in the last 24 hours: %d.\n", t.AddedByReviews(now))
	if len(filedTo) > 0 {
		fmt.Fprintf(&b, "\nOther findings of these reviews are filed in %s already: do not file them again.\n", strings.Join(filedTo, ", "))
	}
	b.WriteString("\nOpen points on that work, of every review that sent it back:\n")
	for _, p := range points[:min(len(points), maxLimitPoints)] {
		b.WriteString("- " + clipped(pointLine(p), 400) + " " + rating(p) + "\n")
	}
	if more := len(points) - maxLimitPoints; more > 0 {
		fmt.Fprintf(&b, "- and %d more\n", more)
	}
	b.WriteString("\nRecommended: " + recommended(points))
	return b.String()
}

func recommended(points []taskmodel.ReviewPoint) string {
	switch {
	case slices.ContainsFunc(points, func(p taskmodel.ReviewPoint) bool { return p.HoldsLimit() }):
		return "keep going, because an unfixed blocker stands that can happen."
	case slices.ContainsFunc(points, func(p taskmodel.ReviewPoint) bool { return p.Severity == taskmodel.SeverityBlocker }):
		return "accept with follow-ups, because every open blocker is new this round or theoretical."
	}
	return "accept with follow-ups, because no blocker is open."
}

// rating says how likely a point is and whether an earlier round had it.
func rating(p taskmodel.ReviewPoint) string {
	age := "new this round"
	if p.Unfixed {
		age = "unfixed from an earlier round"
	}
	return "(likelihood: " + cmp.Or(p.Likelihood, "not rated") + "; " + age + ")"
}

func clipped(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit]) + "…"
	}
	return s
}
