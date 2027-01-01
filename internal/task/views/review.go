package views

import (
	"fmt"
	"slices"
	"strings"

	spendmodel "iamhero.dev/internal/spend/model"
	spendviews "iamhero.dev/internal/spend/views"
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
	FollowUps   []model.ReviewPoint // includes nits kept only in this review
	FollowUp    string
	Unfiled     bool // findings that a task will still get
	Checked     []string
	NotChecked  []string
	Void        string // why an ok counts for nothing, "" when it counts
	// ForRelease: the review is about one commit of the main branch that no report of the
	// task names. Only the release of that commit counts it; the task keeps its status.
	ForRelease bool
	SHA        string // first digits of the reviewed commit, "" when not known
	Price      string // of the hosted session that gave it, "" when not known
	session    string
}

// WithReviewPrices adds what each hosted review cost, by the session of its reviewer.
func (d ReportsData) WithReviewPrices(prices map[string]spendmodel.ReviewPrice) ReportsData {
	for i := range d.Reviews {
		p := prices[d.Reviews[i].session]
		if p.USD > 0 {
			d.Reviews[i].Price = spendviews.Money(p.USD)
		}
		if p.USD > 0 && p.Floor {
			d.Reviews[i].Price = "≥ " + d.Reviews[i].Price
		}
	}
	return d
}

// buildReviews picks the structured review comments, newest first.
func buildReviews(comments []*model.Comment, reader Reader) []ReviewView {
	var out []ReviewView
	for i := len(comments) - 1; i >= 0; i-- {
		c := comments[i]
		if c.Type != model.CommentReview || c.Review == nil {
			continue
		}
		r := c.Review
		_, session, _ := strings.Cut(c.AuthorID, "#")
		v := ReviewView{
			Author: reader.author(c), IsAgent: c.AuthorType == "agent",
			At: clock(c.CreatedAt), TimeAgo: FormatTimeAgo(c.CreatedAt), ISO: c.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
			Verdict: r.Verdict, Summary: r.Summary, Points: r.Points, FollowUps: r.FollowUps, FollowUp: r.FollowUpTask, Unfiled: waitsForTask(r.Unfiled), Checked: r.Checked, NotChecked: r.NotChecked, SHA: r.ShortSHA(), ForRelease: r.About != "", Void: r.WhyVoid(), session: session,
		}
		if v.ForRelease && v.SHA == "" {
			v.SHA = r.About[:min(8, len(r.About))]
		}
		out = append(out, v)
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

func verdictClass(r *ReviewView) string {
	switch {
	case r.Verdict == model.ReviewBack:
		return "t-s-red"
	case r.Void != "":
		return "t-s-out"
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

// waitsForTask is the filing sweep's own rule: a stored nit makes no task.
func waitsForTask(ps []model.ReviewPoint) bool {
	return slices.ContainsFunc(ps, func(p model.ReviewPoint) bool { return p.Severity != model.SeverityNit })
}
