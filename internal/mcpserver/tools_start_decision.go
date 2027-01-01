package mcpserver

import (
	"context"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// startDecision starts a hosted Codex session that answers a decision comment.
// It is no review: one can go on meanwhile, and nothing on the task changes.
func (s *Server) startDecision(ctx context.Context, t *taskmodel.Task, in *StartReviewIn, sid string) (*mcp.CallToolResult, HandoffOut, error) {
	switch {
	case s.hosted == nil:
		return nil, HandoffOut{}, errx.Conflict("this server hosts no Codex sessions")
	case sid != "" || in.SHA != "" || in.Brief != "" || in.Again || in.Reason != "":
		return nil, HandoffOut{}, errx.Validation("kind decision takes only comment_id: leave sha, session_id, brief, again and reason out, or ask an open session with send_session_message")
	case !isOrchestrator(ctx) && !strings.EqualFold(strings.TrimSpace(in.Reviewer), hostedReviewer):
		return nil, HandoffOut{}, errx.Validation("only the reviewer Codex answers a decision this way")
	}
	comments, err := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return nil, HandoffOut{}, err
	}
	i := slices.IndexFunc(comments, func(c *taskmodel.Comment) bool { return c.ID.Hex() == strings.TrimSpace(in.CommentID) })
	if i < 0 || comments[i].Type != taskmodel.CommentDecision {
		return nil, HandoffOut{}, errx.Validation("comment_id names no comment of type decision on " + t.Key)
	}
	if err = s.criticalFirst(ctx, t); err != nil {
		return nil, HandoffOut{}, err
	}
	if err = s.hosted.Start(ctx, &runner.CommitReviewStart{RunID: bson.NewObjectID(), Task: t, Decision: comments[i]}); err != nil {
		return nil, HandoffOut{}, err
	}
	return nil, HandoffOut{
		TaskKey: t.Key, Assignment: assignmentView(t.Assignment), ReviewInProgress: reviewHoldView(t.ReviewHold),
		Note: "a hosted Codex session answers the decision: send no message, its comment of type decision comes by itself. When it ends without one, a comment on the task says why",
	}, nil
}
