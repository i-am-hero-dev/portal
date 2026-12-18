// Package mcpserver — tools_report.go: report_progress, the structured
// way for an agent to say where a task stands. The task page shows the
// latest report as a pinned card (done / verified / left / commits /
// risks); comment_task stays for plain notes.
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// CommitIn is one commit in a report.
type CommitIn struct {
	SHA   string `json:"sha" jsonschema:"commit sha, 7-40 hex characters"`
	Title string `json:"title,omitempty" jsonschema:"commit subject line"`
	URL   string `json:"url,omitempty" jsonschema:"https link to the commit, e.g. on GitHub"`
}

// ReportIn is the report_progress input.
type ReportIn struct {
	TaskKey       string     `json:"task_key" jsonschema:"task key such as HERO-12"`
	State         string     `json:"state,omitempty" jsonschema:"working (default), ready_for_review or blocked"`
	Summary       string     `json:"summary" jsonschema:"one sentence: where the task stands, max 300 characters"`
	Done          []string   `json:"done,omitempty" jsonschema:"what was done, one item each"`
	Verified      []string   `json:"verified,omitempty" jsonschema:"how it was verified: tests, browser checks, prod checks"`
	Left          []string   `json:"left,omitempty" jsonschema:"what is still left"`
	Risks         []string   `json:"risks,omitempty" jsonschema:"assumptions or risks the owner should know"`
	Commits       []CommitIn `json:"commits,omitempty" jsonschema:"commits this work produced"`
	ProgressDone  int        `json:"progress_done,omitempty" jsonschema:"steps done (with progress_total)"`
	ProgressTotal int        `json:"progress_total,omitempty" jsonschema:"steps in total, max 100"`
	// Scenarios answers the task's acceptance scenarios (HERO-140).
	HandOverAnyway bool               `json:"hand_over_anyway,omitempty" jsonschema:"with ready_for_review: move to review although some scenarios stay unanswered"`
	Scenarios      []ScenarioResultIn `json:"scenarios,omitempty" jsonschema:"one answer per acceptance scenario of the task (get_task lists them; see guide topic scenarios)"`
}

func (s *Server) registerReportTools() {
	addTool(s.mcp, &mcp.Tool{
		Name: "report_progress",
		Description: "Post a progress report on a task: a summary plus done / verified / left / risks lists and the commits. " +
			"The task page pins the latest report as a card. Use it when you finish a piece of work or hand it over for review " +
			"(state ready_for_review, which also moves the task to review along the workflow; the result says the status it ended in). " +
			"When the task has acceptance scenarios, answer each in scenarios with real evidence (test or command output as text, screenshots only for @ui). " +
			"Use comment_task for short notes.",
	}, s.reportProgress)
}

func (s *Server) reportProgress(ctx context.Context, _ *mcp.CallToolRequest, in ReportIn) (*mcp.CallToolResult, CommentOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, CommentOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, CommentOut{}, err
	}
	r := &taskmodel.Report{
		State: in.State, Summary: in.Summary, Done: in.Done, Verified: in.Verified, Left: in.Left, Risks: in.Risks,
		ProgressDone: in.ProgressDone, ProgressTotal: in.ProgressTotal,
	}
	for _, c := range in.Commits {
		r.Commits = append(r.Commits, taskmodel.CommitRef{SHA: c.SHA, Title: c.Title, URL: c.URL})
	}
	if r.Scenarios, err = s.scenarioResults(ctx, t, in.Scenarios); err != nil {
		return nil, CommentOut{}, err
	}
	c, err := s.cfg.Comments.CreateReport(ctx, t.ID.Hex(), r)
	if err != nil {
		return nil, CommentOut{}, err
	}
	// The latest report's answers go onto the task for the list scorecard
	// (this also archives the owner's verdicts on the older answers). A
	// report that answers no scenario (an interim "working" note) leaves the
	// previous answers and verdicts alone: they are not new answers to judge.
	if ed, ok := s.cfg.Tasks.(task.ScenarioEditor); ok && len(t.Scenarios) > 0 && len(r.Scenarios) > 0 {
		if rerr := ed.RecordAnswers(ctx, t.ID.Hex(), r.Scenarios); rerr != nil {
			s.cfg.Logger.Warn("record scenario answers", zap.String("task", t.Key), zap.Error(rerr))
		}
	}
	out := CommentOut{CommentID: c.ID.Hex()}
	if in.State == reportReadyForReview {
		out.Status, out.Note = s.moveToReview(ctx, t, in.HandOverAnyway)
	}
	return nil, out, nil
}
