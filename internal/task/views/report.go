package views

import (
	"strconv"
	"strings"

	"iamhero.dev/internal/task/model"
)

// ReportView is one progress report as the task page shows it.
type ReportView struct {
	N        int // 1-based number in the task's report sequence
	Author   string
	IsAgent  bool
	At       string // absolute clock time
	TimeAgo  string
	ISO      string // datetime attribute
	State    string // working, ready_for_review, blocked
	Summary  string
	Done     []string
	Verified []string
	Left     []string
	Risks    []string
	PreReads []string // one line each; nil when the report does not say
	// Covered are the tasks that have the work, for a hand-over without code.
	Covered []model.CoveredBy
	Commits []CommitView
	// ProgressDone/ProgressTotal draw the segment bar when Total > 0.
	ProgressDone, ProgressTotal int
	// Answers are the report's scenario answers; Scenarios are
	// filled by WithScenarios for the latest report only.
	Answers   []model.ScenarioResult
	Scenarios []ScenarioAnswerView
	Score     *model.Scorecard // nil without scenarios or answers
}

// CommitView is a commit chip: short sha, title, optional https link.
type CommitView struct {
	Short, Title, URL string
}

// ReportsData feeds the report card: the latest report and the earlier
// ones (newest first) folded under it.
type ReportsData struct {
	TaskID  string
	Latest  *ReportView
	Earlier []ReportView
	// Reviews are the structured reviews, newest first.
	Reviews []ReviewView
	// Delivery is the task's delivery record for display; nil
	// when there is none. Only a merged or deployed stage is shown, as
	// machine evidence next to the scenarios.
	Delivery *DeliveryView
}

// triggers adds the push of the task's runs: the price of a review is known only
// after its verdict, when the session has ended. That push waits while an earlier
// report or review is open, which the new card would close.
func (d ReportsData) triggers() string {
	return fieldTriggers("report", d.TaskID) + ", run-changed-" + d.TaskID + " from:body delay:1s"
}

// BuildReports picks the report comments (oldest first in the input) and
// numbers them.
func BuildReports(taskID string, comments []*model.Comment, reader Reader) ReportsData {
	d := ReportsData{TaskID: taskID, Reviews: buildReviews(comments, reader)}
	var all []ReportView
	for _, c := range comments {
		if c.Type != model.CommentReport || c.Report == nil {
			continue
		}
		r := c.Report
		v := ReportView{
			N: len(all) + 1, Author: reader.author(c), IsAgent: c.AuthorType == "agent",
			At: clock(c.CreatedAt), TimeAgo: FormatTimeAgo(c.CreatedAt), ISO: c.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
			State: r.State, Summary: r.Summary, Done: r.Done, Verified: r.Verified, Left: r.Left, Risks: r.Risks,
			ProgressDone: r.ProgressDone, ProgressTotal: r.ProgressTotal, Answers: r.Scenarios, PreReads: r.PreReadLines(), Covered: r.CoveredBy,
		}
		for _, cm := range r.Commits {
			short := cm.SHA
			if len(short) > 7 {
				short = short[:7]
			}
			v.Commits = append(v.Commits, CommitView{Short: short, Title: cm.Title, URL: cm.URL})
		}
		all = append(all, v)
	}
	if len(all) == 0 {
		return d
	}
	d.Latest = &all[len(all)-1]
	for i := len(all) - 2; i >= 0; i-- {
		d.Earlier = append(d.Earlier, all[i])
	}
	return d
}

// stateLabel and stateClass show a report state as a chip.
func stateLabel(s string) string { return strings.ToUpper(strings.ReplaceAll(s, "_", " ")) }

func stateClass(s string) string {
	switch s {
	case model.ReportReadyForReview:
		return "t-s-green"
	case model.ReportBlocked:
		return "t-s-red"
	}
	return "t-s-amber"
}

// segs returns on/off flags for the progress bar.
func segs(done, total int) []bool {
	out := make([]bool, total)
	for i := range out {
		out[i] = i < done
	}
	return out
}

// earlierLabel is the fold title: "1 earlier report", "3 earlier reports".
func earlierLabel(n int) string {
	if n == 1 {
		return "1 earlier report"
	}
	return strconv.Itoa(n) + " earlier reports"
}

// sheetTrigger: the sheet refreshes when the page changes the task
// (comments, status, schedule) and, on the live tabs, when the server
// pushes a change or agent activity for this task. A click on the card's
// freshness dot ("fresh-refresh") re-fetches it too. Without the push
// stream the live tabs fall back to a slow poll.
func sheetTrigger(tab, taskID string) string {
	// Activity refreshes its log part only (ActivityLog), so the schedule
	// editor above it is never replaced mid-edit.
	if tab == "activity" {
		return "none"
	}
	switch tab {
	case "agent":
		return fieldTriggers("liveness", taskID) + ", task-panel-agentnotes-" + taskID + " from:body, agent-activity-" + taskID + " from:body"
	case "sessions":
		return fieldTriggers("liveness", taskID) + ", agent-activity-" + taskID + " from:body"
	}
	return fieldTriggers("head", taskID) // assistant: status, claim, questions and other changes of the head
}
