// report_review.go: the review of a hand-over that has no commit. The report is what is read.
package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// CloseRule says whether an agent may close a task, as the release service does.
type CloseRule interface {
	MayCloseUnread(ctx context.Context, t *taskmodel.Task) error
}

// WithCloseRule lets the ok of a report review close its task.
func (s *Server) WithCloseRule(r CloseRule) { s.closeRule = r }

// errNoReport refuses a start without sha for a task that has a commit to read.
var errNoReport = errx.Validation("sha must be the full commit id, 40 hex digits: only a task in review whose newest hand-over has no commit, with no open pull request, is reviewed without one")

// reportFor is the hand-over of t that a review without a commit reads, nil when there is none.
func (s *Server) reportFor(ctx context.Context, t *taskmodel.Task) (*taskmodel.Comment, []*taskmodel.Comment, error) {
	if t.WorkStatus() != taskmodel.StatusReview {
		return nil, nil, nil
	}
	rec, err := s.deliveryOf(ctx, t.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("load the delivery record: %w", err)
	}
	if len(rec.OwnPRs()) > 0 {
		return nil, nil, nil
	}
	comments, err := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return nil, nil, fmt.Errorf("load the comments: %w", err)
	}
	return taskmodel.ReportToReview(comments), comments, nil
}

func (s *Server) startReportReview(ctx context.Context, t *taskmodel.Task, in *StartReviewIn, sid string) (*mcp.CallToolResult, HandoffOut, error) {
	brief := strings.TrimSpace(in.Brief)
	switch {
	case in.Again || in.Measure || strings.TrimSpace(in.Reason) != "":
		return nil, HandoffOut{}, errx.Validation("again, reason and measure_only go with a commit: leave them out without sha")
	case utf8.RuneCountInString(brief) > maxBrief:
		return nil, HandoffOut{}, errx.Validation(fmt.Sprintf("brief is over %d characters", maxBrief))
	}
	seen := t.VerdictCommit // as read before the comments: a verdict since then refuses the start
	report, comments, err := s.reportFor(ctx, t)
	if err != nil {
		return nil, HandoffOut{}, err
	}
	if report == nil {
		return nil, HandoffOut{}, errNoReport
	}
	if taskmodel.ReportAnswered(comments, report.ID) {
		return nil, HandoffOut{}, task.ErrAlreadyReviewed.Wrap(fmt.Errorf("%s: the newest hand-over has its verdict", t.Key))
	}
	input := &task.ReviewStartInput{Report: report.ID, Seen: seen, Reviewer: in.Reviewer, Model: in.Model, SessionID: sid, TTL: time.Duration(in.TTLMinutes) * time.Minute}
	if err = s.settleFirst(ctx, t); err != nil {
		return nil, HandoffOut{}, err
	}
	hosted, claude, err := s.whoReads(ctx, t, in, sid)
	if err != nil {
		return nil, HandoffOut{}, err
	}
	input.ByCodex = hosted && !claude || strings.HasPrefix(sid, "codex-")
	if hosted {
		return s.startHostedReview(ctx, t, input, &runner.CommitReviewStart{Brief: brief, Report: report}, claude)
	}
	if brief != "" {
		return nil, HandoffOut{}, errx.Validation("a brief reaches only a hosted review: send it to the session with send_session_message")
	}
	if err = s.independentOnReport(ctx, t, sid); err != nil {
		return nil, HandoffOut{}, err
	}
	r, err := s.reserveReview(ctx, t, input)
	if err != nil {
		return nil, HandoffOut{}, err
	}
	s.stopReplaced(ctx, t)
	return nil, HandoffOut{TaskKey: t.Key, Assignment: assignmentView(t.Assignment), ReviewInProgress: reviewHoldView(r)}, nil
}

// markReport ties a verdict to the report its review read. One whose review is over, or
// whose report is not what the task waits with any more, is a record and changes nothing.
func (s *Server) markReport(ctx context.Context, t *taskmodel.Task, r *taskmodel.Review, reviewID, sha string, held bool) error {
	id := strings.TrimSpace(reviewID)
	i := slices.IndexFunc(t.StartedReviews, func(st taskmodel.StartedReview) bool { return st.ID.Hex() == id })
	switch {
	case held && !t.ReviewHold.Report.IsZero():
		r.Report = t.ReviewHold.Report
	case i >= 0 && !t.StartedReviews[i].Report.IsZero():
		r.Report, r.Late = t.StartedReviews[i].Report, true
		return nil
	case id == "" && strings.TrimSpace(sha) == "" && r.Verdict == taskmodel.ReviewOK:
		return s.bindReport(ctx, t, r)
	default:
		return nil
	}
	report, _, err := s.reportFor(ctx, t)
	if err != nil {
		return err
	}
	r.Late = report == nil || report.ID != r.Report
	return nil
}

// bindReport: an ok that names no review and no commit, while a report waits, is about that
// report, so that the model of who gives it is checked like that of a started review.
func (s *Server) bindReport(ctx context.Context, t *taskmodel.Task, r *taskmodel.Review) error {
	rec, err := s.deliveryOf(ctx, t.ID)
	if err != nil {
		return fmt.Errorf("load the delivery record: %w", err)
	}
	if len(rec.OwnPRs()) > 0 {
		return nil
	}
	comments, err := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return fmt.Errorf("load the comments: %w", err)
	}
	if c := taskmodel.ReportToReview(comments); c != nil {
		r.Report = c.ID
	}
	return nil
}

// closeReported closes the task after a clean ok of a report review. A refusal of the
// close rule leaves the task with its ok, which the orchestrator is told of.
func (s *Server) closeReported(ctx context.Context, t *taskmodel.Task, r *taskmodel.Review, status, note string, kept bool) (string, string) {
	open := slices.ContainsFunc(r.Points, func(p taskmodel.ReviewPoint) bool { return p.Severity != taskmodel.SeverityNit })
	if s.closeRule == nil || r.Report.IsZero() || !r.Accepts() || r.ReviewerUnknown || open || !kept {
		return status, note
	}
	moved := false
	now, err := s.cfg.Tasks.GetByKey(ctx, t.Key)
	if err == nil {
		err = s.closeRule.MayCloseUnread(ctx, now)
	}
	if err == nil {
		// Asked right before the write: a newer report or pull request moves no status.
		tasks := automerge.TestedTasks{ServiceTasks: automerge.ServiceTasks{Tasks: s.cfg.Tasks}}
		moved, err = tasks.MoveStatusWhile(ctx, now, taskmodel.StatusDone, func(ctx context.Context) (bool, error) {
			report, _, rerr := s.reportFor(ctx, now)
			return report != nil && report.ID == r.Report, rerr
		})
	}
	said := "closed: the report has its ok"
	switch {
	case err != nil:
		logctx.L(ctx, s.cfg.Logger).Info("task not closed after the ok of its report", zap.String("task", t.Key), zap.Error(err))
		said = "not closed: " + err.Error()
	case !moved:
		said = "not closed: the task changed meanwhile"
	default:
		status = taskmodel.StatusDone
	}
	return status, strings.TrimPrefix(note+"; "+said, "; ")
}
