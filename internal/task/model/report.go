// Package model — report.go defines agent progress reports: structured
// snapshots of where a task stands (done, verified, left, commits, risks),
// stored as a comment of type "report" so they also reach the activity
// log and webhooks. The task page pins the latest one as a card.
package model

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// CommentReport is the comment type of a progress report.
const CommentReport = "report"

// Report states.
const (
	ReportWorking        = "working"
	ReportReadyForReview = "ready_for_review"
	ReportBlocked        = "blocked"
)

// Report is the structured part of a report comment.
type Report struct {
	State    string      `bson:"state"              json:"state"`
	Summary  string      `bson:"summary"            json:"summary"`
	Done     []string    `bson:"done,omitempty"     json:"done,omitempty"`
	Verified []string    `bson:"verified,omitempty" json:"verified,omitempty"`
	Left     []string    `bson:"left,omitempty"     json:"left,omitempty"`
	Risks    []string    `bson:"risks,omitempty"    json:"risks,omitempty"`
	Commits  []CommitRef `bson:"commits,omitempty"  json:"commits,omitempty"`
	// Progress is ProgressDone of ProgressTotal steps; both 0 = not shown.
	ProgressDone  int `bson:"progressDone,omitempty"  json:"progressDone,omitempty"`
	ProgressTotal int `bson:"progressTotal,omitempty" json:"progressTotal,omitempty"`
	// Scenarios answers the task's acceptance scenarios; checked
	// by CheckScenarioResults against the task when the report is posted.
	Scenarios []ScenarioResult `bson:"scenarios,omitempty" json:"scenarios,omitempty"`
	// NoCode: the work has no code, so no pull request goes with the hand-over.
	NoCode bool `bson:"noCode,omitempty" json:"no_code,omitempty"`
	// CoveredBy are the tasks that have the work, for a hand-over without code.
	CoveredBy []CoveredBy `bson:"coveredBy,omitempty" json:"covered_by,omitempty"`
	// PreReads are the reads by another model before the hand-over. Without
	// omitempty: an empty list says that there was none, nil that nobody told.
	PreReads []PreRead `bson:"preReads" json:"pre_reads"`
	// HolderID is the actor id that held the task when a client that names its
	// session only with claim_task (Codex, Pi) reported under its bare token: the
	// report is that session's. "" otherwise.
	HolderID string `bson:"holderID,omitempty" json:"-"`
}

// CommitRef is one commit a report points to.
type CommitRef struct {
	SHA   string `bson:"sha"           json:"sha"`
	Title string `bson:"title"         json:"title,omitempty"`
	URL   string `bson:"url,omitempty" json:"url,omitempty"` // https only
}

// Report limits keep one card readable.
const (
	maxReportItems   = 20
	maxReportItemLen = 500
	maxSummaryLen    = MaxReviewSummary
)

var shaRe = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// Normalize trims the report and checks it. Errors are plain sentences
// for the agent (the service wraps them as validation errors).
func (r *Report) Normalize() error {
	if r.State == "" {
		r.State = ReportWorking
	}
	switch r.State {
	case ReportWorking, ReportReadyForReview, ReportBlocked:
	default:
		return fmt.Errorf("state must be working, ready_for_review or blocked")
	}
	r.Summary = strings.TrimSpace(r.Summary)
	if r.Summary == "" || len([]rune(r.Summary)) > maxSummaryLen {
		return fmt.Errorf("summary is required, max %d characters", maxSummaryLen)
	}
	for _, list := range []*[]string{&r.Done, &r.Verified, &r.Left, &r.Risks} {
		clean, err := cleanItems(*list)
		if err != nil {
			return err
		}
		*list = clean
	}
	if len(r.Commits) > maxReportItems {
		return fmt.Errorf("at most %d commits", maxReportItems)
	}
	for i := range r.Commits {
		c := &r.Commits[i]
		c.SHA = strings.ToLower(strings.TrimSpace(c.SHA))
		c.Title = strings.TrimSpace(c.Title)
		c.URL = strings.TrimSpace(c.URL)
		if !shaRe.MatchString(c.SHA) {
			return fmt.Errorf("commit sha %q must be 7-40 hex characters", c.SHA)
		}
		if len([]rune(c.Title)) > maxReportItemLen {
			return fmt.Errorf("commit title too long")
		}
		if c.URL != "" {
			u, err := url.Parse(c.URL)
			if err != nil || u.Scheme != "https" || u.Host == "" {
				return fmt.Errorf("commit url must be https")
			}
		}
	}
	if r.NoCode && len(r.Commits) > 0 {
		return fmt.Errorf("no_code says there is nothing to commit: leave out no_code or the commits")
	}
	if r.ProgressDone < 0 || r.ProgressTotal < 0 || r.ProgressTotal > 100 || r.ProgressDone > r.ProgressTotal {
		return fmt.Errorf("progress must be 0 <= done <= total <= 100")
	}
	if err := r.normalizeCoveredBy(); err != nil {
		return err
	}
	return normalizePreReads(r.PreReads)
}

func cleanItems(in []string) ([]string, error) {
	if len(in) > maxReportItems {
		return nil, fmt.Errorf("at most %d items per list", maxReportItems)
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if len([]rune(s)) > maxReportItemLen {
			return nil, fmt.Errorf("an item is longer than %d characters", maxReportItemLen)
		}
		out = append(out, s)
	}
	return out, nil
}

// Markdown renders the report as plain markdown: the comment body, for
// webhooks, the activity log and anything that does not know reports.
func (r *Report) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "**%s** — %s\n", strings.ReplaceAll(r.State, "_", " "), r.Summary)
	section := func(title string, items []string) {
		if len(items) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n%s:\n", title)
		for _, it := range items {
			fmt.Fprintf(&b, "- %s\n", it)
		}
	}
	if r.NoCode {
		b.WriteString("\nNo code in this work.\n")
	}
	section("Covered by", r.coveredLines())
	section("Pre-reads", r.PreReadLines())
	section("Done", r.Done)
	section("Verified", r.Verified)
	section("Left", r.Left)
	section("Risks", r.Risks)
	if len(r.Commits) > 0 {
		b.WriteString("\nCommits:\n")
		for _, c := range r.Commits {
			if c.URL != "" {
				fmt.Fprintf(&b, "- [%s](%s) %s\n", c.SHA, c.URL, c.Title)
			} else {
				fmt.Fprintf(&b, "- %s %s\n", c.SHA, c.Title)
			}
		}
	}
	return b.String()
}
