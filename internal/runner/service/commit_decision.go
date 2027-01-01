package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Why a hosted Codex session does not answer a decision comment.
var (
	ErrNoDecisionHost = errx.Conflict("no computer of yours that is on hosts Codex sessions that answer a decision (an up-to-date runner with codexSessions on): send the request to an open Codex session with send_session_message")
	ErrCodexDecision  = errx.Conflict("Codex wrote this decision comment or holds the task on it, so another model has to answer it")
	ErrDecisionDone   = errx.Conflict("a hosted Codex session answered this decision comment already: read the comments of the task")
)

// decisionMachine is the machine whose hosted Codex answers the decision comment
// c of t. Who worked on the task does not matter, only whose word the comment waits for.
func (s *CommitReviews) decisionMachine(ctx context.Context, t *taskmodel.Task, c *taskmodel.Comment) (*model.Runner, error) {
	if t.AnswerOf(c) != taskmodel.ModelCodex {
		return nil, ErrCodexDecision
	}
	machine, err := s.host(ctx, model.CodexDecisions)
	if err != nil {
		return nil, err
	}
	if machine == nil {
		return nil, ErrNoDecisionHost
	}
	runs, err := s.Runs.DecisionRuns(ctx, t.ID, c.ID, 0)
	if err != nil {
		return nil, fmt.Errorf("load the hosted sessions of %s: %w", t.Key, err)
	}
	comments, err := s.Comments.FindByTaskID(ctx, t.ID)
	if err != nil {
		return nil, fmt.Errorf("load the comments of %s: %w", t.Key, err)
	}
	if slices.ContainsFunc(runs, func(r *model.Run) bool { return DecisionAnswered(r, comments) }) {
		return nil, ErrDecisionDone
	}
	silent := silentRuns(runs)
	if silent >= maxNoVerdict {
		return nil, errx.Conflict(fmt.Sprintf("%d hosted Codex sessions gave no answer to this comment: read why in the comments of %s, or ask an open Codex session", silent, t.Key))
	}
	return machine, nil
}

// silentRuns counts the runs, none of which answered, that ended by themselves.
func silentRuns(runs []*model.Run) int {
	n := 0
	for _, r := range runs {
		if r.CountsAsSilent() {
			n++
		}
	}
	return n
}

// decisionText is the comment for the prompt: in a long history get_task does not
// return it any more.
func decisionText(c *taskmodel.Comment) string {
	return "\n\nThe decision comment " + c.ID.Hex() + ", as it was when this session was asked for\n" + c.Body
}

// DecisionAnswered reports whether the session of r wrote its answer.
func DecisionAnswered(r *model.Run, comments []*taskmodel.Comment) bool {
	return slices.ContainsFunc(comments, func(c *taskmodel.Comment) bool {
		return c.Type == taskmodel.CommentDecision && strings.HasSuffix(c.AuthorID, "#"+model.CommitReviewer(r.ID))
	})
}
