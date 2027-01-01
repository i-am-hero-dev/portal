package mcpserver

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// maxToldBrief leaves room for the task and the reason: a message takes 4000.
const maxToldBrief = 3400

// startToldReview starts a review of a commit that has its verdict by an open
// session. The brief is all there is to read, so iamhero sends it, and a review
// whose brief cannot be sent does not stay.
func (s *Server) startToldReview(ctx context.Context, t *taskmodel.Task, in *task.ReviewStartInput, brief string, measure bool) (*mcp.CallToolResult, HandoffOut, error) {
	switch {
	case in.SessionID == "":
		return nil, HandoffOut{}, errx.Validation("again needs a reviewer that gets the brief: the reviewer Codex without a session_id, or Claude for work of Codex, or the session_id of an open session")
	case utf8.RuneCountInString(brief) > maxToldBrief:
		return nil, HandoffOut{}, errx.Validation(fmt.Sprintf("a brief for an open session is over %d characters", maxToldBrief))
	case s.cfg.Sessions == nil || s.cfg.SessionMessages == nil:
		return nil, HandoffOut{}, errx.Conflict("this server sends no messages to sessions, so nobody would get the brief")
	}
	msg := SendSessionMessageIn{SessionID: in.SessionID}
	if err := s.refuseMismatch(ctx, &msg, t); err != nil {
		return nil, HandoffOut{}, err
	}
	// Recorded first: of two callers only the one that got the review sends.
	r, err := s.reserveReview(ctx, t, in)
	if err != nil {
		return nil, HandoffOut{}, err
	}
	scope := "This comes on top of the whole review."
	if measure {
		scope = "The commit has its ok already: do only what is asked here."
	}
	msg.Text = fmt.Sprintf("Review %s once more at %s: %s.\n\n%s\n\n%s "+
		"Answer with review_task, task_key %s, review_id %s and your own session_id.", t.Key, r.SHA, r.Again, brief, scope, t.Key, r.ID.Hex())
	res, sent, err := s.queueMessage(ctx, msg)
	if err != nil || res != nil {
		// A caller that hung up must not leave a review that nobody was told of.
		if eerr := s.cfg.Handoffs.EndReview(context.WithoutCancel(ctx), t.ID.Hex(), r.ID.Hex()); eerr != nil {
			logctx.L(ctx, s.cfg.Logger).Warn("review of an unsent brief stays until it expires", zap.String("task", t.Key), zap.Error(eerr))
		}
		return res, HandoffOut{TaskKey: t.Key, LimitedOut: sent.LimitedOut}, err
	}
	s.stopReplaced(ctx, t)
	return nil, HandoffOut{
		TaskKey: t.Key, Assignment: assignmentView(t.Assignment), ReviewInProgress: reviewHoldView(r),
		Note: "iamhero sent the brief and the review_id to the session: send no message",
	}, nil
}
