package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentmsg"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/runner"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/sessionrelay"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskread"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// kindTask is start_review for the text of a task.
const kindTask = "task"

// TaskReader is the review of a task's text before its first hand-out;
// *taskread.Service satisfies it.
type TaskReader interface {
	Check(ctx context.Context, t *taskmodel.Task, sessionID string) (taskread.Pass, error)
	// ForSession is Check for an open session, which may get the step to settle a text.
	ForSession(ctx context.Context, t *taskmodel.Task, sessionID string) (taskread.Pass, error)
	HandedOut(ctx context.Context, t *taskmodel.Task, p taskread.Pass) error
	NotStarted(ctx context.Context, t *taskmodel.Task, id bson.ObjectID, err error) error
	Start(ctx context.Context, t *taskmodel.Task, id bson.ObjectID, sessionID string, ttl time.Duration) (*taskmodel.Reading, error)
	Cancel(ctx context.Context, t *taskmodel.Task, id bson.ObjectID, why string, noReader bool) error
	Answer(ctx context.Context, t *taskmodel.Task, id bson.ObjectID, sessionID string, a *taskread.Answer) (stale bool, note string, err error)
}

// mayHandOut says whether t may go to sessionID ("" = a new run).
func (s *Server) mayHandOut(ctx context.Context, t *taskmodel.Task, sessionID string) (taskread.Pass, error) {
	if s.reader == nil {
		return taskread.Pass{}, nil
	}
	if sessionID == "" {
		return s.reader.Check(ctx, t, "")
	}
	return s.reader.ForSession(ctx, t, sessionID)
}

// handedOut records the first hand-out of t.
func (s *Server) handedOut(ctx context.Context, t *taskmodel.Task, p taskread.Pass) error {
	if s.reader == nil || p.Settle != nil { // the text is no first work on the task
		return nil
	}
	if err := s.reader.HandedOut(ctx, t, p); err != nil {
		return fmt.Errorf("the hand-out is not recorded on the task: %w", err)
	}
	return nil
}

// lastLook is mayHandOut for the task as it is now, right before it goes out. pass gets
// what counts: the text or the tiers may have changed since the first look. Another step
// than the one that is recorded and written in the message does not go out.
func (s *Server) lastLook(ctx context.Context, taskID bson.ObjectID, sessionID string, pass *taskread.Pass) error {
	if s.reader == nil {
		return nil
	}
	t, err := s.cfg.Tasks.GetByID(ctx, taskID.Hex())
	if err != nil {
		return err
	}
	before := pass.Settle
	if *pass, err = s.mayHandOut(ctx, t, sessionID); err != nil {
		return err
	}
	if (before == nil) != (pass.Settle == nil) || before != nil && *before != *pass.Settle {
		return task.ErrHandoffChanged
	}
	return nil
}

// stepContext marks the message of a step to settle a text: it is shown only while a runs.
func stepContext(ctx context.Context, a *taskmodel.Assignment) context.Context {
	ctx = agentmsg.WithStoreBefore(ctx, a.StoreBefore())
	if a.Settle == nil {
		return ctx
	}
	return agentmsg.WithSettles(ctx)
}

// stillAssigned refuses the message of an assignment that was withdrawn, given back or
// replaced since it was stored: its session has nothing to do on the task any more.
func (s *Server) stillAssigned(ctx context.Context, taskID bson.ObjectID, a *taskmodel.Assignment) error {
	t, err := s.cfg.Tasks.GetByID(ctx, taskID.Hex())
	if gone := (*errx.Error)(nil); errors.As(err, &gone) && gone.Kind() == errx.KindNotFound {
		return task.ErrHandoffChanged
	}
	if err != nil {
		return err
	}
	if !t.Assignment.ActiveAt(utc.Now()) || t.Assignment.ID != a.ID {
		return task.ErrHandoffChanged
	}
	return nil
}

// recallVoid takes the stored message back when valid refuses it now. No error: the message
// counts as sent. So it does when a session has it already (it may have claimed the task, which
// ends the assignment too), and when that cannot be read.
func (s *Server) recallVoid(ctx context.Context, id bson.ObjectID, valid func(context.Context) error) error {
	void := valid(ctx)
	if void == nil {
		return nil
	}
	if !errors.Is(void, task.ErrHandoffChanged) {
		logctx.L(ctx, s.cfg.Logger).Warn("assignment not read after its message", zap.String("message", id.Hex()), zap.Error(void))
		return nil
	}
	if !s.recall(ctx, id) {
		return nil
	}
	return void
}

// recall reports whether the message was taken back before anybody had it.
func (s *Server) recall(ctx context.Context, id bson.ObjectID) bool {
	recalled, err := s.cfg.SessionMessages.Recall(ctx, id)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("message of an ended assignment stays", zap.String("message", id.Hex()), zap.Error(err))
	}
	return recalled
}

// startReading starts Codex on the text of t: a hosted session, or the open one that
// is named.
func (s *Server) startReading(ctx context.Context, t *taskmodel.Task, in *StartReviewIn, sid string) (*mcp.CallToolResult, HandoffOut, error) {
	switch {
	case s.reader == nil:
		return nil, HandoffOut{}, errx.Conflict("this server does not review the text of tasks")
	case in.SHA != "" || in.CommentID != "" || in.Brief != "" || in.Again || in.Reason != "":
		return nil, HandoffOut{}, errx.Validation("kind task takes no sha, comment_id, brief, again or reason: it reads the text of the task")
	case !isOrchestrator(ctx) && !strings.EqualFold(strings.TrimSpace(in.Reviewer), hostedReviewer):
		return nil, HandoffOut{}, errx.Validation("only the reviewer Codex reads the text of a task")
	}
	id, ttl := bson.NewObjectID(), time.Duration(in.TTLMinutes)*time.Minute
	if err := s.settleFirst(ctx, t); err != nil {
		return nil, HandoffOut{}, err
	}
	if sid != "" {
		return s.askReader(ctx, t, id, sid, ttl)
	}
	if s.hosted == nil {
		return nil, HandoffOut{}, errx.Conflict("this server hosts no Codex sessions: give the session_id of an open one")
	}
	if err := s.criticalFirst(ctx, t); err != nil {
		return nil, HandoffOut{}, err
	}
	runID, before := bson.NewObjectID(), t.Reading
	r, err := s.reader.Start(ctx, t, id, runnermodel.CommitReviewer(runID), ttl)
	if err != nil {
		return nil, HandoffOut{}, err
	}
	if err = s.hosted.Start(ctx, &runner.CommitReviewStart{RunID: runID, Task: t, Reading: id}); err != nil {
		s.cancelReading(ctx, t, id, err)
		s.stopReader(ctx, t, before) // replaced all the same
		return nil, HandoffOut{}, err
	}
	s.stopReader(ctx, t, before)
	return nil, HandoffOut{
		TaskKey: t.Key, Assignment: assignmentView(t.Assignment), ReviewInProgress: reviewHoldView(t.ReviewHold), Reading: readingView(t, r),
		Note: "a hosted Codex session reads the text: send no message, its answer comes as a comment that starts with \"Spec review\". When it ends without one, a comment on the task says why",
	}, nil
}

// stopReader ends the hosted session that was reading a text nobody needs any more.
func (s *Server) stopReader(ctx context.Context, t *taskmodel.Task, r *taskmodel.Reading) {
	if r == nil || r.Outcome != "" || s.hosted == nil {
		return
	}
	runID, hosted := runnermodel.CommitReviewerRun(r.SessionID)
	if !hosted {
		return
	}
	if err := s.hosted.Stop(context.WithoutCancel(ctx), r.ID, runID, "its reading was ended, or replaced as the text changed"); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("stop the run that read an older text", zap.String("task", t.Key), zap.String("run", runID.Hex()), zap.Error(err))
	}
}

// askReader asks an open Codex session that the project lists for reviews.
func (s *Server) askReader(ctx context.Context, t *taskmodel.Task, id bson.ObjectID, sid string, ttl time.Duration) (*mcp.CallToolResult, HandoffOut, error) {
	if s.orchestrators == nil || s.cfg.Sessions == nil || s.cfg.SessionMessages == nil {
		return nil, HandoffOut{}, errx.Conflict("this server sends no messages to sessions, so none can be asked")
	}
	fit, err := s.orchestrators.ReviewSessions(ctx, t.ProjectID)
	if err != nil {
		return nil, HandoffOut{}, fmt.Errorf("read which sessions review: %w", err)
	}
	fit = slices.DeleteFunc(slices.Clone(fit), func(f string) bool { return !strings.HasPrefix(f, sessionrelay.CodexPrefix) })
	if !slices.Contains(fit, sid) {
		return nil, HandoffOut{}, errx.Conflict("session " + sid + " is no Codex session that reviews by the orchestrator settings of this project; nothing was started. " +
			s.fitting(ctx, t.ProjectID, "Codex sessions that may read it", orchmodel.UseReviews, fit))
	}
	msg := SendSessionMessageIn{SessionID: sid, Text: fmt.Sprintf(readerText, t.Key, id.Hex())}
	if err = s.refuseMismatch(ctx, &msg, t); err != nil {
		return nil, HandoffOut{}, err
	}
	if err = s.checkAwaySession(ctx, sid, orchmodel.UseReviews); err != nil {
		return nil, HandoffOut{}, err
	}
	if err = s.criticalFirst(ctx, t); err != nil {
		return nil, HandoffOut{}, err
	}
	before := t.Reading
	r, err := s.reader.Start(ctx, t, id, sid, ttl)
	if err != nil {
		return nil, HandoffOut{}, err
	}
	res, sent, err := s.queueMessage(ctx, msg)
	if err != nil || res != nil {
		s.cancelReading(ctx, t, id, err)
		s.stopReader(ctx, t, before) // replaced all the same
		return res, HandoffOut{TaskKey: t.Key, LimitedOut: sent.LimitedOut}, err
	}
	s.stopReader(ctx, t, before)
	return nil, HandoffOut{
		TaskKey: t.Key, Assignment: assignmentView(t.Assignment), ReviewInProgress: reviewHoldView(t.ReviewHold), Reading: readingView(t, r),
		Note: "iamhero asked the session: send no message, its answer comes as a comment that starts with \"Spec review\"",
	}, nil
}

// readerText is what an open session is asked.
const readerText = `Read the text of %[1]s before anybody works on it: the text to judge is text_review.text of get_task (comments: true), also when the task says something else by now. Read its parent task, and the code and docs it touches. Do not claim it and change no files.

Say whether an agent can start with this text (outcome ready) or something has to be settled first (outcome back, with points: a needed split, a contradiction, a choice between two real ways). Then what the author of the code has to know: states, races, tests, out_of_scope; an empty list says there are none.

Answer once with answer_reading, task_key %[1]s, reading_id %[2]s and your own session_id.`

// cancelReading ends a reading that could not start and keeps why.
func (s *Server) cancelReading(ctx context.Context, t *taskmodel.Task, id bson.ObjectID, err error) {
	if err = s.reader.NotStarted(ctx, t, id, err); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("reading without a reader stays until it expires", zap.String("task", t.Key), zap.Error(err))
	}
}
