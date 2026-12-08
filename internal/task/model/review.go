// Package model — review.go defines reviews: a structured verdict on work
// handed over for review (HERO-225), written by the owner's agent or any
// other agent. Stored as a comment of type "review" (body = the same
// review as markdown, for webhooks and the activity log); the task page
// shows the latest one as a card next to the report.
package model

import (
	"fmt"
	"strings"
)

// A review comment has type CommentReview (comment.go). Older ones are
// plain text (Review nil); structured ones carry Review.

// Review verdicts.
const (
	ReviewOK   = "ok"   // accepted: stays in review for the owner
	ReviewBack = "back" // more work: the task goes back to in_progress
)

// Point severities.
const (
	SeverityBlocker = "blocker" // the Done is not met
	SeverityShould  = "should"  // should be fixed before it is done
	SeverityNit     = "nit"     // optional
)

// Review is the structured part of a review comment.
type Review struct {
	Verdict string        `bson:"verdict"              json:"verdict"`
	Summary string        `bson:"summary"              json:"summary"`
	Points  []ReviewPoint `bson:"points,omitempty"     json:"points,omitempty"`
	// Checked is what the reviewer looked at and how (prod, browser, tests);
	// NotChecked what they could not or did not.
	Checked    []string `bson:"checked,omitempty"    json:"checked,omitempty"`
	NotChecked []string `bson:"notChecked,omitempty" json:"notChecked,omitempty"`
}

// ReviewPoint is one finding: how bad, where, what, and the fix if known.
type ReviewPoint struct {
	Severity string `bson:"severity"      json:"severity"`
	Where    string `bson:"where"         json:"where"`
	What     string `bson:"what"          json:"what"`
	Fix      string `bson:"fix,omitempty" json:"fix,omitempty"`
}

// Normalize trims the review and checks it; errors are plain sentences
// for the agent.
func (r *Review) Normalize() error {
	switch r.Verdict {
	case ReviewOK, ReviewBack:
	default:
		return fmt.Errorf("verdict must be ok or back")
	}
	r.Summary = strings.TrimSpace(r.Summary)
	if r.Summary == "" || len([]rune(r.Summary)) > maxSummaryLen {
		return fmt.Errorf("summary is required, max %d characters", maxSummaryLen)
	}
	if len(r.Points) > maxReportItems {
		return fmt.Errorf("at most %d points", maxReportItems)
	}
	for i := range r.Points {
		p := &r.Points[i]
		p.Severity, p.Where, p.What, p.Fix = strings.TrimSpace(p.Severity), strings.TrimSpace(p.Where), strings.TrimSpace(p.What), strings.TrimSpace(p.Fix)
		switch p.Severity {
		case SeverityBlocker, SeverityShould, SeverityNit:
		default:
			return fmt.Errorf("point %d: severity must be blocker, should or nit", i+1)
		}
		if p.What == "" {
			return fmt.Errorf("point %d: what is required", i+1)
		}
		for _, s := range []string{p.Where, p.What, p.Fix} {
			if len([]rune(s)) > maxReportItemLen {
				return fmt.Errorf("point %d is longer than %d characters", i+1, maxReportItemLen)
			}
		}
	}
	if r.Verdict == ReviewBack && len(r.Points) == 0 {
		return fmt.Errorf("a back verdict needs at least one point saying what to fix")
	}
	for _, list := range []*[]string{&r.Checked, &r.NotChecked} {
		clean, err := cleanItems(*list)
		if err != nil {
			return err
		}
		*list = clean
	}
	return nil
}

// Markdown renders the review as plain markdown (the comment body).
func (r *Review) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "**review: %s** — %s\n", r.Verdict, r.Summary)
	for i, p := range r.Points {
		fmt.Fprintf(&b, "\n%d. [%s] ", i+1, p.Severity)
		if p.Where != "" {
			fmt.Fprintf(&b, "%s: ", p.Where)
		}
		b.WriteString(p.What)
		if p.Fix != "" {
			fmt.Fprintf(&b, " → %s", p.Fix)
		}
	}
	if len(r.Points) > 0 {
		b.WriteString("\n")
	}
	for _, s := range []struct {
		title string
		items []string
	}{{"Checked", r.Checked}, {"Not checked", r.NotChecked}} {
		if len(s.items) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n%s:\n", s.title)
		for _, it := range s.items {
			fmt.Fprintf(&b, "- %s\n", it)
		}
	}
	return b.String()
}
