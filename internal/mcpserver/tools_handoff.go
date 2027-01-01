// Package mcpserver — tools_handoff.go: the records of work in flight that
// an orchestrator keeps in iamhero instead of a file of its own: a task
// handed to a session that has not claimed it yet, and a review going on.
package mcpserver

import (
	"context"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// AssignTaskIn is the assign_task input.
type AssignTaskIn struct {
	TaskKey       string `json:"task_key" jsonschema:"task key such as HERO-12"`
	SessionID     string `json:"session_id" jsonschema:"the session that gets the task, from list_sessions"`
	Text          string `json:"text" jsonschema:"the message that hands it over, max 2990 characters; iamhero sends it to the session and adds what to read first: the task, its epic and the tasks beside it"`
	FromSessionID string `json:"from_session_id,omitempty" jsonschema:"your own session id: the answer then comes back to you. An orchestrator run leaves it out"`
	Note          string `json:"note,omitempty" jsonschema:"why this task and this session, max 200 characters; kept with the assignment, not sent"`
	BesideStep    bool   `json:"beside_owner_step,omitempty" jsonschema:"only for other work on a task whose open question waits for the owner; say in text that its step waits for the answer"`
	TTLMinutes    int    `json:"ttl_minutes,omitempty" jsonschema:"how long the task may wait for the session's claim, default 60, max 1440; give more when it is the next task of a busy session"`
}

// AssignTaskOut confirms the assignment and its message.
type AssignTaskOut struct {
	TaskKey    string          `json:"task_key"`
	Assignment *AssignmentView `json:"assignment,omitempty"`
	// Warning says what went wrong after the message had been queued.
	Warning string `json:"warning,omitempty"`
	// Skipped says why the text was not reviewed before the work.
	Skipped string `json:"text_not_reviewed,omitempty"`
	LimitedOut
}

// UnassignTaskIn is the unassign_task input.
type UnassignTaskIn struct {
	TaskKey   string `json:"task_key" jsonschema:"task key such as HERO-12"`
	SessionID string `json:"session_id" jsonschema:"the session the task waits for: your own id when you refuse it, the assignment's session_id when you withdraw it"`
}

// StartReviewIn is the start_review input.
type StartReviewIn struct {
	TaskKey    string `json:"task_key" jsonschema:"task key such as HERO-12"`
	SHA        string `json:"sha,omitempty" jsonschema:"the commit under review, its full id (40 hex digits), a shorter one is refused. Left out only for a hand-over without a commit: the report is reviewed. With an open pull request of the task: its last commit, an earlier one is refused"`
	Kind       string `json:"kind,omitempty" jsonschema:"review (default); decision: a hosted Codex session answers the decision comment comment_id with a comment of the same type, sha, session_id and brief stay empty; task: Codex reads the text of the task before it is handed out, sha and brief stay empty"`
	CommentID  string `json:"comment_id,omitempty" jsonschema:"with kind decision: the comment of type decision to answer"`
	Reviewer   string `json:"reviewer" jsonschema:"who reviews, as the owner should read it: Opus, Codex, a sub-agent's name; max 100 characters"`
	Model      string `json:"model,omitempty" jsonschema:"the reviewer's model, when the name does not say it"`
	SessionID  string `json:"session_id,omitempty" jsonschema:"the reviewer's session id, when it is an open session. Left out with the reviewer Codex: iamhero starts a hosted Codex session that reviews the commit. With the reviewer Claude, for work Codex took part in: a hosted Claude session"`
	Brief      string `json:"brief,omitempty" jsonschema:"what to look at beside the usual, plain text, max 4000 characters. For a hosted review (no session_id), and with again for an open session too (max 3400): iamhero sends it. Example: measure 27 Dec 09:50 to 28 Dec 09:50 UTC in the production access log and answer S3. With again after a back and a later change of the task iamhero writes it when it is empty; yours then has at most 2798 characters, 2198 for an open session"`
	Again      bool   `json:"again,omitempty" jsonschema:"true with a reason: start a hosted review of a commit without a verdict although its reviews ended without one, no brief needed. Or review a commit that has its verdict once more: only for a measurement on production, or after a back when a question was answered or the task was edited since; needs reason, for a measurement also brief and measure_only, and the reviewer Codex (Claude for work of Codex) or the session_id of an open session"`
	Measure    bool   `json:"measure_only,omitempty" jsonschema:"true, with again and a brief: the commit has its ok, and the reviewer does only what the brief asks, such as reading a measurement. Without it a brief comes on top of the whole review. Refused when the newest verdict on the commit is no ok that counts"`
	Reason     string `json:"reason,omitempty" jsonschema:"with again: why, max 200 characters. It is kept with the review"`
	TTLMinutes int    `json:"ttl_minutes,omitempty" jsonschema:"after how long the review counts as abandoned, default 120, max 1440"`
}

// EndReviewIn is the end_review input.
type EndReviewIn struct {
	TaskKey  string `json:"task_key" jsonschema:"task key such as HERO-12"`
	ReviewID string `json:"review_id" jsonschema:"the review_id start_review returned; work_in_flight shows it too. Or the reading_id of text_review in get_task"`
}

// HandoffOut is a task's records after a change.
type HandoffOut struct {
	TaskKey          string          `json:"task_key"`
	Assignment       *AssignmentView `json:"assignment,omitempty"`
	ReviewInProgress *ReviewHoldView `json:"review_in_progress,omitempty"`
	Worktree         string          `json:"worktree,omitempty" jsonschema:"where the reviewer makes a git worktree of the commit, if it needs one: iamhero removes that folder when the review ends"`
	Reading          *ReadingView    `json:"text_review,omitempty"`
	Note             string          `json:"note,omitempty"`
	LimitedOut
}

func (s *Server) registerHandoffTools() {
	if s.cfg.Handoffs == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name: "work_in_flight",
		Description: "What is handed out and not finished: tasks assigned to a session that has not claimed them yet, and reviews in progress, with holder and times. " +
			"\"expired\":true means nobody posted the review in time: look at it, then start again. ended lists how assignments of open tasks ended in the last 24 hours, with the cause for one that ran out: read it before you hand the task out again. " +
			"Example: {\"project_key\":\"HERO\"}.",
		Annotations: readOnly,
	}, s.workInFlight)
	addTool(s.mcp, &mcp.Tool{
		Name: "start_review",
		Description: "Record that a reviewer is reading a task's commit, before the reviewer starts. A task has one review at a time: " +
			"a second start is refused with the reviewer's name. A commit that has its verdict is refused too: nothing in it is new. " +
			"A hand-over without a commit is reviewed with no sha: the reviewer reads the report. With an open pull request name its last commit: a first review reads everything the branch adds, a hosted one after a back only the fix and the points of that back. " +
			"Two things are reviewed there, with again and a reason: a measurement on production, with a brief, and a commit that was sent back when a question of the task was answered or the task was edited after that: iamhero then tells the reviewer what changed. Its ok merges a sent-back commit only when the session that sent it back or a person gives it; else push a new commit (an empty one will do). A done or cancelled task can be reviewed too, when its commit is on the default branch and still holds the release; it stays closed unless the verdict is back. Give the returned review_id to the reviewer: review_task with it ends the review, and the folder worktree of the answer, where it may make a git worktree, goes then. " +
			"With the reviewer Codex and no session_id iamhero starts the reviewer itself, a Codex session on the owner's runner: send no message, its verdict comes by itself. For work Codex took part in the reviewer Claude does the same with a Claude session. " +
			"With kind decision and a comment_id such a session answers that decision comment and reviews nothing. With kind task Codex reads the text of a task that nobody has worked on yet: assign_task and start_run ask for it. " +
			"An orchestrator run is refused for a task below critical while a step of a critical task has nobody. " +
			"Example: {\"task_key\":\"HERO-12\",\"sha\":\"a1b2c3d4\",\"reviewer\":\"Codex\"}.",
	}, s.startReview)
	addTool(s.mcp, &mcp.Tool{
		Name:        "end_review",
		Description: "Drop a review in progress that will bring no verdict (the reviewer died or was stopped), or a review of the text of a task, by its reading_id. review_task with the review_id ends it by itself. When iamhero asked for the review itself, a verdict that comes later changes nothing, and iamhero looks for another reviewer.",
	}, s.endReview)
	addTool(s.mcp, &mcp.Tool{
		Name:        "unassign_task",
		Description: "End an assignment that was not claimed: you refuse a task handed to your session, or withdraw one you handed out. claim_task ends it by itself. An orchestrator run is refused for one that ran out while its message can still arrive.",
	}, s.unassignTask)
	if s.cfg.Sessions == nil || s.cfg.SessionMessages == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name: "assign_task",
		Description: "Hand a task to a session: records the assignment and sends text to the session, in one call. " +
			"Refused with the holder's name while the task is assigned or claimed; nothing is sent then. An orchestrator run is refused a task below critical while a step of a critical task has nobody; the error names both. Also refused for a session that does not work in the task's project (list_sessions with project_key shows those that do). Refused too when the work was handed over and an open question with owner_hands waits for the owner: its step goes to a session only after the answer; beside_owner_step is for other work on that task. When the message cannot be sent, nothing stays recorded, unless the session or a runner has it already: then the assignment stands. " +
			"When the review of the task's text sent it back, the session gets only the step to settle that text (assignment.step settle_text): it does not claim the task, iamhero ends the step when the text changed and has it read again. " +
			"The assignment ends when the task is claimed, with unassign_task, or after ttl_minutes. " +
			"After it ran out or was refused, the task is refused while its message can still arrive: the error says until when; wait. " +
			"Example: {\"task_key\":\"HERO-12\",\"session_id\":\"<id>\",\"from_session_id\":\"<your id>\",\"text\":\"HERO-12 is yours\"}.",
	}, s.assignTask)
}

func (s *Server) assignTask(ctx context.Context, _ *mcp.CallToolRequest, in AssignTaskIn) (*mcp.CallToolResult, AssignTaskOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	t, sid, err := s.handoffTask(ctx, in.TaskKey, in.SessionID)
	if err != nil {
		return nil, AssignTaskOut{}, err
	}
	if err = s.checkRoleSession(ctx, t, sid); err != nil {
		return nil, AssignTaskOut{}, err
	}
	if err = s.checkSilentSession(ctx, t, sid); err != nil {
		return nil, AssignTaskOut{}, err
	}
	if err = s.checkAwaySession(ctx, sid, orchmodel.UseTasks); err != nil {
		return nil, AssignTaskOut{}, err
	}
	if q := t.OwnersStep(); q != nil && !in.BesideStep {
		return nil, AssignTaskOut{}, errx.Conflict(fmt.Sprintf("the work on %s was handed over, and its open question %s waits for something only the owner can give: no session gets that step before the answer. For other work on the task send beside_owner_step true and say in text that the step waits for the owner", t.Key, q.ID))
	}
	msg := SendSessionMessageIn{SessionID: sid, Text: in.Text, FromSessionID: senderID(ctx, in.FromSessionID)}
	if err = s.refuseMismatch(ctx, &msg, t); err != nil {
		return nil, AssignTaskOut{}, err
	}
	if err = s.refuseAtLimit(ctx, sid); err != nil {
		return nil, AssignTaskOut{}, err
	}
	back, err := s.authorFirst(ctx, t, sid)
	if err != nil {
		return nil, AssignTaskOut{}, err
	}
	pass, err := s.mayHandOut(ctx, t, sid)
	if err != nil {
		return nil, AssignTaskOut{}, err
	}
	start := newStart{back: back, settle: pass.Settle}
	if err = s.mayStartNew(ctx, t, start); err != nil {
		return nil, AssignTaskOut{}, err
	}
	if msg.Text, err = s.handOverText(ctx, t, in.Text, back != nil && back.SessionID == sid && !back.Declined, pass.Settle); err != nil {
		return nil, AssignTaskOut{}, err
	}
	message := bson.NewObjectID()
	input := task.AssignInput{SessionID: sid, MessageID: message.Hex(), Note: in.Note, Settle: pass.Settle, TTL: time.Duration(in.TTLMinutes) * time.Minute}
	if r := s.findTarget(ctx, nil, sid); r != nil {
		input.SessionName = r.DisplayName()
	}
	if err = s.criticalFirst(ctx, t); err != nil {
		return nil, AssignTaskOut{}, err
	}
	// Recorded first, with the id of the message: of two callers only the one that got the
	// record sends, and a session that reads the message at once is known to have the task.
	a, err := s.cfg.Handoffs.Assign(ctx, t.ID.Hex(), input)
	if err != nil {
		return nil, AssignTaskOut{}, err
	}
	var res *mcp.CallToolResult
	var sent SendSessionMessageOut
	err = s.lastLook(ctx, t.ID, sid, &pass)
	if err == nil && back != nil && isOrchestrator(ctx) {
		err = s.notQueued(ctx, t, sid) // it may have taken other work since the first look
	}
	if err == nil {
		res, sent, err = s.queueMessageAs(stepContext(ctx, a), message, &msg, s.stillGoesOut(t, a, start))
	}
	if err != nil || res != nil {
		// A caller that hung up must not leave a record without its message.
		if !s.cancelUnsent(context.WithoutCancel(ctx), t, message, a) && err != nil {
			err = fmt.Errorf("%w; the assignment to %s stands until it expires", err, a.SessionID)
		}
		return res, AssignTaskOut{TaskKey: t.Key, LimitedOut: sent.LimitedOut}, err
	}
	out := AssignTaskOut{TaskKey: t.Key, Assignment: assignmentView(a), Skipped: pass.Note}
	if herr := s.handedOut(context.WithoutCancel(ctx), t, pass); herr != nil {
		out.Warning = herr.Error()
	}
	return nil, out, nil
}

// cancelUnsent takes a back once its message can reach nobody, stored or not. Else it stays,
// and the result is false.
func (s *Server) cancelUnsent(ctx context.Context, t *taskmodel.Task, message bson.ObjectID, a *taskmodel.Assignment) bool {
	free, err := s.cfg.SessionMessages.GiveUp(ctx, message, a.SessionID)
	if err == nil && free {
		err = s.cfg.Handoffs.CancelAssignment(ctx, t.ID.Hex(), a)
	}
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("assignment of an unsent message stays until it expires", zap.String("task", t.Key), zap.Error(err))
	}
	return free && err == nil
}

// handoffTask checks the scope and the session id and loads the task.
func (s *Server) handoffTask(ctx context.Context, key, sessionID string) (*taskmodel.Task, string, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksDispatch); err != nil {
		return nil, "", err
	}
	return s.sessionTask(ctx, key, sessionID)
}

// sessionTask checks the session id and loads the task.
func (s *Server) sessionTask(ctx context.Context, key, sessionID string) (*taskmodel.Task, string, error) {
	sid, err := cleanSessionID(sessionID)
	if err != nil {
		return nil, "", err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, key)
	return t, sid, err
}

func (s *Server) unassignTask(ctx context.Context, _ *mcp.CallToolRequest, in UnassignTaskIn) (*mcp.CallToolResult, HandoffOut, error) {
	// The session that was handed the task may refuse it.
	if !tokenhandlers.HasScope(ctx, tokenmodel.ScopeTasksWork) {
		if err := requireScope(ctx, tokenmodel.ScopeTasksDispatch); err != nil {
			return nil, HandoffOut{}, err
		}
	}
	t, sid, err := s.sessionTask(ctx, in.TaskKey, in.SessionID)
	if err != nil {
		return nil, HandoffOut{}, err
	}
	if err := s.withdraw(ctx, t, sid); err != nil {
		return nil, HandoffOut{}, err
	}
	return nil, HandoffOut{TaskKey: t.Key, ReviewInProgress: reviewHoldView(t.ReviewHold)}, nil
}
