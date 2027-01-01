package mcpserver

import (
	"context"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// claudeReviewer is the name that asks for a hosted Claude session.
const claudeReviewer = "Claude"

// whoReads tells whether iamhero starts the reviewer itself, and whether that is Claude:
// when it is named and Codex did a part of the work. On other work the name Claude is a
// sub-agent of the caller, and an orchestrator run, which has none, gets Codex.
func (s *Server) whoReads(ctx context.Context, t *taskmodel.Task, in *StartReviewIn, sessionID string) (hosted, claude bool, err error) {
	if s.hosted == nil || sessionID != "" {
		return false, false, nil
	}
	name := strings.TrimSpace(in.Reviewer)
	if strings.EqualFold(name, claudeReviewer) {
		if claude, err = s.hosted.ByCodex(ctx, t); err != nil {
			return false, false, err
		}
	}
	return claude || isOrchestrator(ctx) || strings.EqualFold(name, hostedReviewer), claude, nil
}

// seatHosted checks that a hosted session can review the commit and names it in in as the
// reviewer. model is the Claude model it runs, "" for Codex.
func (s *Server) seatHosted(ctx context.Context, t *taskmodel.Task, in *task.ReviewStartInput, runID bson.ObjectID, claude bool) (model string, err error) {
	sha := strings.ToLower(strings.TrimSpace(in.SHA))
	if !claude {
		in.Reviewer, in.SessionID = hostedReviewer, runnermodel.CommitReviewer(runID)
		return "", s.hosted.Ready(ctx, t, sha)
	}
	if model, err = s.hosted.ReadyClaude(ctx, t, sha); err != nil {
		return "", err
	}
	in.Reviewer, in.Model, in.SessionID = claudeReviewer, model, runnermodel.ClaudeReviewer(runID)
	return model, nil
}
