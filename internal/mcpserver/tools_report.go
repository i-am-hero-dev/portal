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
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// CommitIn is one commit in a report.
type CommitIn struct {
	SHA   string `json:"sha" jsonschema:"commit sha, 7-40 hex characters"`
	Title string `json:"title,omitempty" jsonschema:"commit subject line"`
	URL   string `json:"url,omitempty" jsonschema:"https link to the commit, e.g. on GitHub"`
}

// ReportIn is the report_progress input.
type ReportIn struct {
	TaskKey       string        `json:"task_key" jsonschema:"task key such as HERO-12"`
	State         string        `json:"state,omitempty" jsonschema:"working (default), ready_for_review or blocked"`
	Summary       string        `json:"summary" jsonschema:"one sentence: where the task stands, max 300 characters"`
	Done          []string      `json:"done,omitempty" jsonschema:"what was done, one item each"`
	Verified      []string      `json:"verified,omitempty" jsonschema:"how it was verified: tests, browser checks, prod checks"`
	Left          []string      `json:"left,omitempty" jsonschema:"what is still left"`
	Risks         []string      `json:"risks,omitempty" jsonschema:"assumptions or risks the owner should know"`
	Commits       []CommitIn    `json:"commits,omitempty" jsonschema:"commits this work produced"`
	NoCode        bool          `json:"no_code,omitempty" jsonschema:"with ready_for_review: the work has no code, so it has no pull request; needed only in a project that hands over with pull requests"`
	ProgressDone  int           `json:"progress_done,omitempty" jsonschema:"steps done (with progress_total)"`
	ProgressTotal int           `json:"progress_total,omitempty" jsonschema:"steps in total, max 100"`
	PreReads      []PreReadIn   `json:"pre_reads,omitempty" jsonschema:"with ready_for_review: one entry per read of the work by another model before this hand-over, [] when there was none"`
	CoveredBy     []CoveredByIn `json:"covered_by,omitempty" jsonschema:"only with ready_for_review and no_code true: the other tasks that have this work, one entry per part"`
	// Scenarios answers the task's acceptance scenarios.
	HandOverAnyway bool               `json:"hand_over_anyway,omitempty" jsonschema:"with ready_for_review: move to review although some scenarios stay unanswered"`
	Scenarios      []ScenarioResultIn `json:"scenarios,omitempty" jsonschema:"one answer per acceptance scenario of the task (get_task lists them; see guide topic scenarios)"`
}

// PreReadIn is one read of the work before the hand-over.
type PreReadIn struct {
	Model    string            `json:"model" jsonschema:"the model that read it, such as Claude Fable; max 60 characters"`
	CostUSD  *float64          `json:"cost_usd,omitempty" jsonschema:"what the read cost in USD; leave it out when you do not know, never guess"`
	Findings PreReadFindingsIn `json:"findings" jsonschema:"how many findings by severity"`
	Fixed    int               `json:"fixed" jsonschema:"how many of the findings were fixed before the hand-over"`
	Classes  []string          `json:"classes,omitempty" jsonschema:"kinds of the findings in a few words each, such as lost update or missing test; max 10"`
}

// PreReadFindingsIn counts findings by severity.
type PreReadFindingsIn struct {
	Blocker int `json:"blocker,omitempty"`
	Should  int `json:"should,omitempty"`
	Nit     int `json:"nit,omitempty"`
}

// preReads keeps nil (not told) apart from an empty list (there was none).
func preReads(in []PreReadIn) []taskmodel.PreRead {
	if in == nil {
		return nil
	}
	out := make([]taskmodel.PreRead, len(in))
	for i, p := range in {
		out[i] = taskmodel.PreRead{Model: p.Model, CostUSD: p.CostUSD, Findings: taskmodel.PreReadFindings(p.Findings), Fixed: p.Fixed, Classes: p.Classes}
	}
	return out
}

func (s *Server) registerReportTools() {
	addTool(s.mcp, &mcp.Tool{
		Name: "report_progress",
		Description: "Post a progress report on a task: a summary plus done / verified / left / risks lists and the commits. " +
			"The task page pins the latest report as a card. Use it when you finish a piece of work or hand it over for review " +
			"(state ready_for_review, which also moves the task to review along the workflow; the result says the status it ended in). " +
			"When the task has acceptance scenarios, answer each in scenarios with real evidence (test or command output as text, screenshots only for @ui). " +
			"In a project that works through pull requests ready_for_review needs the task's pull request (open_pr), or no_code true. " +
			"When other tasks have all of the work, name them in covered_by with no_code true. " +
			"With ready_for_review say in pre_reads who read the work before: model, cost, findings, how many were fixed; [] when nobody did. " +
			"A diagram or document that is committed to the repo is not uploaded: add_link it with kind file at its commit. " +
			"Use comment_task for short notes.",
	}, s.reportProgress)
}

func (s *Server) reportProgress(ctx context.Context, _ *mcp.CallToolRequest, in ReportIn) (*mcp.CallToolResult, CommentOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	if err := requireScope(ctx, model.ScopeTasksWork); err != nil {
		return nil, CommentOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, CommentOut{}, err
	}
	r := &taskmodel.Report{
		State: in.State, Summary: in.Summary, Done: in.Done, Verified: in.Verified, Left: in.Left, Risks: in.Risks, NoCode: in.NoCode,
		ProgressDone: in.ProgressDone, ProgressTotal: in.ProgressTotal, PreReads: preReads(in.PreReads),
	}
	for _, c := range in.Commits {
		r.Commits = append(r.Commits, taskmodel.CommitRef{SHA: c.SHA, Title: c.Title, URL: c.URL})
	}
	for _, c := range in.CoveredBy {
		r.CoveredBy = append(r.CoveredBy, taskmodel.CoveredBy(c))
	}
	if r.Scenarios, err = s.scenarioResults(ctx, t, in.Scenarios); err != nil {
		return nil, CommentOut{}, err
	}
	if err = r.Normalize(); err != nil { // before anything it names is looked up
		return nil, CommentOut{}, errx.Validation(err.Error())
	}
	if err = s.checkCovered(ctx, t, r.CoveredBy); err != nil {
		return nil, CommentOut{}, err
	}
	if in.State == reportReadyForReview {
		gate := &task.BackGate{Comments: s.cfg.Comments, Heads: s.cfg.Deliveries, History: s.cfg.Tasks.DescriptionHistory}
		if s.pulls != nil {
			gate.Heads = headsNow{s.pulls, t}
		}
		if err = gate.CheckHandBack(ctx, t, r); err != nil {
			return nil, CommentOut{}, err
		}
	}
	if in.State == reportReadyForReview && s.pulls != nil {
		if err = s.pulls.CheckHandOver(ctx, t, r); err != nil {
			return nil, CommentOut{}, err
		}
	}
	c, err := s.cfg.Comments.CreateReport(ctx, t.ID.Hex(), r)
	if err != nil {
		return nil, CommentOut{}, err
	}
	out := CommentOut{CommentID: c.ID.Hex()}
	if in.State == reportReadyForReview {
		out.Status, out.Note = s.moveToReview(ctx, t, in.HandOverAnyway)
		s.handedOver(ctx, t)
		out.Status, out.Note = s.stillHandedOver(ctx, t, out.Status, out.Note, in.HandOverAnyway)
	}
	return nil, out, nil
}

// handedOver tells about every report that hands a task over, also when the task
// is in review already: a later commit needs a review of its own.
func (s *Server) handedOver(ctx context.Context, t *taskmodel.Task) {
	h, ok := s.cfg.Tasks.(task.HandOvers)
	if !ok {
		return
	}
	if err := h.HandedOver(ctx, t.ID); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("review of the hand-over not planned", zap.String("task", t.Key), zap.Error(err))
	}
}
