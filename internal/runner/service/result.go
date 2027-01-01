package service

import (
	"context"
	"slices"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// Reports reads the comments of a task, reports among them (the comment service).
type Reports interface {
	ListByTask(ctx context.Context, taskID string) ([]*taskmodel.Comment, error)
}

// SetReports enables the hand-over of runs that leave no commits.
func (s *Runs) SetReports(r Reports) { s.reports = r }

// reasonField is Run.Reason in a stored run.
const reasonField = "reason"

// Why a run without commits is not handed over.
const (
	nothingReported = "the session left no commits and reported nothing; the task stays out of review"
	reportedBlocked = "the session reported that it is blocked; the task stays out of review"
	askedTheOwner   = "the session asked a question that is not answered yet; the task stays out of review"
)

// noResult is why a run without commits has nothing to review, "" when its
// agent reported a result.
func (s *Runs) noResult(ctx context.Context, r *model.Run) (string, error) {
	ids, ok := s.tokens.(RunTokenIDs)
	if !ok || s.reports == nil || r.Orchestrator != nil {
		return "", errx.Forbidden("this run hands no result over")
	}
	ctx = tenant.Set(ctx, r.TenantID)
	own, err := ids.RunTokenIDs(ctx, r.TenantID, r.ID.Hex())
	if err != nil {
		return "", err
	}
	comments, err := s.reports.ListByTask(ctx, r.TaskID.Hex())
	if err != nil {
		return "", err
	}
	var last *taskmodel.Comment
	for _, c := range comments {
		if c.Report != nil && slices.Contains(own, c.AuthorID) && (last == nil || c.CreatedAt.After(last.CreatedAt)) {
			last = c
		}
	}
	if last == nil {
		return nothingReported, nil
	}
	if last.Report.State == taskmodel.ReportBlocked {
		return reportedBlocked, nil
	}
	t, err := s.cfg.Tasks.GetByID(ctx, r.TaskID.Hex())
	if err != nil {
		return "", err
	}
	for i := range t.Questions {
		q := &t.Questions[i]
		unanswered := q.Answer == "" || q.AnsweredWith == taskmodel.AnswerMoot // closed, but nobody decided it
		if unanswered && !q.IsSplitProposal() && q.AskedAt.After(r.CreatedAt) {
			return askedTheOwner, nil
		}
	}
	return "", nil
}
