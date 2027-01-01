package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/runner"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// HostedReviews starts Codex and Claude sessions on the owner's runner that review a commit.
type HostedReviews interface {
	// Ready says why none can review this commit, nil when one can.
	Ready(ctx context.Context, t *taskmodel.Task, sha string) error
	// ByCodex reports whether Codex did a part of the work, so that Claude has to review it.
	ByCodex(ctx context.Context, t *taskmodel.Task) (bool, error)
	// ReadyClaude is Ready for a Claude session, with the model it runs: one that did none of the work.
	ReadyClaude(ctx context.Context, t *taskmodel.Task, sha string) (string, error)
	Start(ctx context.Context, in *runner.CommitReviewStart) error
	// Stop ends the run, only if it was started for this review.
	Stop(ctx context.Context, reviewID, runID bson.ObjectID, reason string) error
	// VerdictCode is what the verdict of the run has to name, "" when nothing.
	VerdictCode(ctx context.Context, runID bson.ObjectID) (string, error)
	// ChangedFiles are the files that the commit under review changes, nil when not known.
	ChangedFiles(ctx context.Context, runID bson.ObjectID) ([]string, error)
}

const (
	hostedReviewer = "Codex"
	maxBrief       = 4000 // characters
)

// WithHostedReviews lets start_review start the reviewer itself.
func (s *Server) WithHostedReviews(h HostedReviews) { s.hosted = h }

func (s *Server) startReview(ctx context.Context, _ *mcp.CallToolRequest, in StartReviewIn) (*mcp.CallToolResult, HandoffOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	t, sid, err := s.handoffTask(ctx, in.TaskKey, in.SessionID)
	if err != nil {
		return nil, HandoffOut{}, err
	}
	switch in.Kind {
	case "", "review":
	case taskmodel.CommentDecision:
		return s.startDecision(ctx, t, &in, sid)
	case kindTask:
		return s.startReading(ctx, t, &in, sid)
	default:
		return nil, HandoffOut{}, errx.Validation("kind is review, decision or task")
	}
	if in.CommentID != "" {
		return nil, HandoffOut{}, errx.Validation("comment_id goes with kind decision")
	}
	if _, hosted := runnermodel.CommitReviewerRun(sid); hosted {
		return nil, HandoffOut{}, errx.Validation("session_id names a hosted review: leave it out, with the reviewer Codex, or Claude for work of Codex, to start one")
	}
	if err = s.checkRoleReviewer(ctx, t, sid); err != nil {
		return nil, HandoffOut{}, err
	}
	if strings.TrimSpace(in.SHA) == "" {
		return s.startReportReview(ctx, t, &in, sid)
	}
	again := strings.TrimSpace(in.Reason)
	if in.Again != (again != "") {
		return nil, HandoffOut{}, errx.Validation("again and reason go together: why a commit that has its verdict is reviewed once more")
	}
	if err = s.settleFirst(ctx, t); err != nil {
		return nil, HandoffOut{}, err
	}
	input := &task.ReviewStartInput{Again: again, SHA: in.SHA, Reviewer: in.Reviewer, Model: in.Model, SessionID: sid, TTL: time.Duration(in.TTLMinutes) * time.Minute}
	if err = s.namePR(ctx, t, input); err != nil {
		return nil, HandoffOut{}, err
	}
	if err = s.checkTested(ctx, t, input.SHA); err != nil {
		return nil, HandoffOut{}, err
	}
	hosted, claude, err := s.whoReads(ctx, t, &in, sid)
	if err != nil {
		return nil, HandoffOut{}, err
	}
	codex := hosted && !claude || strings.HasPrefix(sid, "codex-") || strings.Contains(strings.ToLower(in.Reviewer), "codex")
	if input.CommitOnly, err = s.mayStart(ctx, t, input.SHA, codex, in.Again); err != nil {
		return nil, HandoffOut{}, err
	}
	input.Covers, input.Lacking = s.coversCommit(t, input.SHA), s.lacksReview(t, input.SHA, codex)
	input.ByCodex, input.CodexNeeded = codex, s.codexNeeded(t, input.SHA)
	// Nobody could read a review that an orchestrator run starts for no session.
	brief := strings.TrimSpace(in.Brief)
	if utf8.RuneCountInString(brief) > maxBrief {
		return nil, HandoffOut{}, errx.Validation(fmt.Sprintf("brief is over %d characters", maxBrief))
	}
	if in.Measure {
		if err = s.mayMeasure(ctx, t, input, brief); err != nil {
			return nil, HandoffOut{}, err
		}
	}
	bare := false // again for a commit without a verdict needs no brief
	if hosted && in.Again {
		ctx = runner.AllowAfterSilence(ctx) // the caller said why
		if brief == "" {
			if bare, err = s.noVerdictOn(ctx, t, input); err != nil {
				return nil, HandoffOut{}, err
			}
			input.OnlyUnread = bare
		}
	}
	input.SpecChanged = func(ctx context.Context, last *taskmodel.Comment) (string, error) {
		change, cerr := s.changeSince(ctx, t, last)
		if cerr != nil || change == nil {
			return "", cerr
		}
		return change.Names(), nil
	}
	if in.Again && !bare {
		change, cerr := s.specChange(ctx, t, input)
		if cerr != nil {
			return nil, HandoffOut{}, cerr
		}
		if change != nil {
			input.After = change.Back.ID
		}
		limit := maxBrief
		if !hosted {
			limit = maxToldBrief
		}
		if brief, err = againBrief(brief, change, limit); err != nil {
			return nil, HandoffOut{}, err
		}
	}
	if hosted {
		return s.startHostedReview(ctx, t, input, &runner.CommitReviewStart{Brief: brief, Measure: in.Measure}, claude)
	}
	if in.Again {
		return s.startToldReview(ctx, t, input, brief, in.Measure)
	}
	if brief != "" {
		return nil, HandoffOut{}, errx.Validation("a brief reaches only a hosted review: leave session_id out, with the reviewer Codex, or Claude for work of Codex, or send the brief to the session with send_session_message")
	}
	r, err := s.reserveReview(ctx, t, input)
	if err != nil {
		return nil, HandoffOut{}, err
	}
	s.stopReplaced(ctx, t)
	return nil, HandoffOut{TaskKey: t.Key, Assignment: assignmentView(t.Assignment), ReviewInProgress: reviewHoldView(r), Worktree: proto.ReviewTree(r.ID.Hex())}, nil
}

// startHostedReview records the review and starts the session that does it, or
// leaves nothing behind. run has what the session is asked beside the usual.
func (s *Server) startHostedReview(ctx context.Context, t *taskmodel.Task, in *task.ReviewStartInput, run *runner.CommitReviewStart, claude bool) (*mcp.CallToolResult, HandoffOut, error) {
	runID := bson.NewObjectID()
	model, err := s.seatHosted(ctx, t, in, runID, claude)
	if err != nil {
		return nil, HandoffOut{}, err
	}
	r, err := s.reserveReview(ctx, t, in)
	if err != nil {
		return nil, HandoffOut{}, err
	}
	s.stopReplaced(ctx, t)
	run.RunID, run.ReviewID, run.Task, run.SHA, run.Model = runID, r.ID, t, r.SHA, model
	run.Release = in.CommitOnly
	if err = s.hosted.Start(ctx, run); err != nil {
		// A caller that hung up must not leave a review that nobody does.
		if eerr := s.cfg.Handoffs.EndReview(context.WithoutCancel(ctx), t.ID.Hex(), r.ID.Hex()); eerr != nil {
			logctx.L(ctx, s.cfg.Logger).Warn("review without a reviewer stays until it expires", zap.String("task", t.Key), zap.Error(eerr))
		}
		return nil, HandoffOut{}, err
	}
	return nil, HandoffOut{
		TaskKey: t.Key, Assignment: assignmentView(t.Assignment), ReviewInProgress: reviewHoldView(r),
		Note: "a hosted " + r.Reviewer + " session reviews it: send no message, the verdict comes by itself. When it ends without one, the review ends and a comment on the task says why",
	}, nil
}

func (s *Server) endReview(ctx context.Context, _ *mcp.CallToolRequest, in EndReviewIn) (*mcp.CallToolResult, HandoffOut, error) {
	t, _, err := s.handoffTask(ctx, in.TaskKey, "")
	if err != nil {
		return nil, HandoffOut{}, err
	}
	if r := t.Reading; s.reader != nil && r != nil && r.ID.Hex() == strings.TrimSpace(in.ReviewID) {
		if err = s.reader.Cancel(ctx, t, r.ID, "somebody ended it", false); err != nil {
			return nil, HandoffOut{}, err
		}
		s.stopReader(ctx, t, r)
		return nil, HandoffOut{TaskKey: t.Key, Assignment: assignmentView(t.Assignment), ReviewInProgress: reviewHoldView(t.ReviewHold)}, nil
	}
	id := strings.TrimSpace(in.ReviewID)
	var ended *reaction.Request
	if s.cfg.Reactions != nil { // first, so that a repeat still finds the place to free
		if ended, err = s.cfg.Reactions.End(ctx, t.ID, id); err != nil {
			return nil, HandoffOut{}, err
		}
	}
	err = s.cfg.Handoffs.EndReview(ctx, t.ID.Hex(), id)
	if ended != nil { // whatever has the place now, its own run is over
		s.stopReviewer(ctx, t, ended.ID, ended.Session)
	}
	if err != nil && (ended == nil || !errors.Is(err, task.ErrReviewNotCurrent)) {
		return nil, HandoffOut{}, err
	}
	out := HandoffOut{TaskKey: t.Key, Assignment: assignmentView(t.Assignment)}
	switch {
	case err != nil: // the task has another review now, or none: only the request was open
		out.ReviewInProgress = reviewHoldView(t.ReviewHold)
	case ended == nil:
		s.stopReplaced(ctx, t)
	}
	if ended != nil {
		out.Note = "a verdict of this review changes nothing any more. It was an automatic review, so iamhero looks for another reviewer of the commit"
		s.tellReactions(ctx, t, ended.Record.SHA)
	}
	return nil, out, nil
}

// stopReplaced ends the hosted session of the review that t had and that is over
// now without its verdict: nobody waits for it, and it costs. The change it
// follows is stored, so a failure is only logged.
func (s *Server) stopReplaced(ctx context.Context, t *taskmodel.Task) {
	if t.ReviewHold != nil {
		s.stopReviewer(ctx, t, t.ReviewHold.ID, t.ReviewHold.SessionID)
	}
}

// stopReviewer stops the run of the review, when its session is a hosted one.
func (s *Server) stopReviewer(ctx context.Context, t *taskmodel.Task, review bson.ObjectID, session string) {
	runID, hosted := runnermodel.CommitReviewerRun(session)
	if !hosted || s.hosted == nil {
		return
	}
	if err := s.hosted.Stop(context.WithoutCancel(ctx), review, runID, "its review was ended or replaced"); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("stop the run of a review that is over", zap.String("task", t.Key), zap.String("run", runID.Hex()), zap.Error(err))
	}
}
