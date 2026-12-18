package views

import (
	"fmt"

	"iamhero.dev/internal/task/model"
)

// ReviewView is one structured review on the task page (HERO-225).
type ReviewView struct {
	Author      string
	IsAgent     bool
	At, TimeAgo string
	ISO         string
	Verdict     string // ok or back
	Summary     string
	Points      []model.ReviewPoint
	Checked     []string
	NotChecked  []string
}

// buildReviews picks the structured review comments, newest first.
func buildReviews(comments []*model.Comment) []ReviewView {
	var out []ReviewView
	for i := len(comments) - 1; i >= 0; i-- {
		c := comments[i]
		if c.Type != model.CommentReview || c.Review == nil {
			continue
		}
		r := c.Review
		out = append(out, ReviewView{
			Author: commentAuthor(c), IsAgent: c.AuthorType == "agent",
			At: clock(c.CreatedAt), TimeAgo: FormatTimeAgo(c.CreatedAt), ISO: c.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
			Verdict: r.Verdict, Summary: r.Summary, Points: r.Points, Checked: r.Checked, NotChecked: r.NotChecked,
		})
	}
	return out
}

// verdictLabel / verdictClass show a verdict as a chip.
func verdictLabel(v string) string {
	if v == model.ReviewBack {
		return "BACK"
	}
	return "OK"
}

func verdictClass(v string) string {
	if v == model.ReviewBack {
		return "t-s-red"
	}
	return "t-s-green"
}

// severityClass colours a point's severity.
func severityClass(s string) string {
	switch s {
	case model.SeverityBlocker:
		return "t-s-red"
	case model.SeverityShould:
		return "t-s-amber"
	}
	return "t-c-gray"
}

// earlierReviews is the fold label of older reviews, with how many sent
// the work back, so a newest OK does not hide an earlier BACK.
func earlierReviews(rs []ReviewView) string {
	back := 0
	for i := range rs {
		if rs[i].Verdict == model.ReviewBack {
			back++
		}
	}
	label := "1 earlier review"
	if len(rs) != 1 {
		label = fmt.Sprintf("%d earlier reviews", len(rs))
	}
	if back > 0 {
		label += fmt.Sprintf(" (%d back)", back)
	}
	return label
}
