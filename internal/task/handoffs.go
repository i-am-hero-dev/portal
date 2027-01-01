package task

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Hand-off errors. The held ones are wrapped with who holds the record.
var (
	ErrAlreadyAssigned  = errx.Conflict("the task is already assigned")
	ErrReviewInProgress = errx.Conflict("the task is already being reviewed")
	ErrAlreadyReviewed  = errx.Conflict("the commit is reviewed already")
	ErrHandoffClosed    = errx.Conflict("the task is done or cancelled")
	ErrSettleRefused    = errx.Conflict("the step to settle this text was given back by this session, or taken from it: give it to another one. The same one can get it again after the owner answered a question of the task, or after another back")
	ErrTextBeingSettled = errx.Conflict("a session settles the points of the review of this text: nobody claims the task before the new text was read. When that session is you, do not claim it: change the description or the scenarios with update_task, the rest goes by itself")
	ErrHandoffChanged   = errx.Conflict("the task changed at the same moment: read it and try again")
	ErrNotAssignedTo    = errx.Conflict("the task is not assigned to this session")
	ErrMessagePending   = errx.Conflict("the message of the last assignment can still arrive: the task is not handed out before")
	ErrReviewNotCurrent = errx.Conflict("this review is not in progress any more")
	ErrHandoffSession   = errx.Validation("session_id is required")
	ErrHandoffReviewer  = errx.Validation("reviewer is required, max 100 characters")
	ErrHandoffText      = errx.Validation("model takes max 100 characters and note max 200")
	ErrReviewReason     = errx.Validation("the reason to review a commit again takes max 200 characters")
	ErrHandoffSHA       = errx.Validation("sha must be the full commit id, 40 hex digits: git rev-parse <sha> prints it")
	ErrHandoffTTL       = errx.Validation("ttl must be between 1 minute and 24 hours")
)

// MaxInFlight caps InFlight: more records than this means nobody ends them.
const MaxInFlight = 200

// MessageHold says until when the message of an expired or refused assignment can still
// arrive, zero when it cannot. For a message that was never stored it bars the id first.
type MessageHold interface {
	Until(ctx context.Context, end *model.AssignmentEnd) (time.Time, error)
}

// AssignInput hands a task to a session.
type AssignInput struct {
	SessionID, SessionName, Note string
	// MessageID is the id that the message with the task will get.
	MessageID string
	TTL       time.Duration // 0 = the default (an hour)
	// Settle is the reading whose back the session settles, nil when it gets the work.
	Settle *bson.ObjectID
	// When narrows it to the task as it was read; nil = any open one.
	When *AssignWhen
}

// AssignWhen is what must hold at the moment of the write, or the assignment is refused with
// ErrHandoffChanged. Nobody may be reviewing the task either.
type AssignWhen struct {
	Status string
	// NotRefusedSince: the session did not refuse the task after it.
	NotRefusedSince time.Time
	// UpdatedAt, when set: the task was not changed since it was read with this time.
	UpdatedAt *time.Time
}

// ReviewStartInput starts a review of one commit.
type ReviewStartInput struct {
	// ID is the id that the review gets; zero: a new one.
	ID                              bson.ObjectID
	SHA, Reviewer, Model, SessionID string
	// Report: see model.ReviewHold. SHA is empty then.
	Report bson.ObjectID
	// Seen, with Report: the last verdict when the caller found the report unanswered.
	Seen *model.VerdictCommit
	// PR is the pull request that SHA is the head of, if any.
	PR  *model.ReviewPR
	TTL time.Duration // 0 = the default (two hours)
	// CommitOnly: see model.ReviewHold.
	CommitOnly bool
	// Again is why a commit that has its verdict is reviewed once more, "" when it is not.
	Again string
	// OnlyUnread: Again passes no verdict, only what else stops a start, as after silent runs.
	OnlyUnread bool
	// SpecChanged names what changed in the text of the task after the verdict last, ""
	// when nothing did or that is no back. Asked only for the words of a refusal. nil:
	// not known.
	SpecChanged func(ctx context.Context, last *model.Comment) (string, error)
	// After is the verdict that Again answers to, zero when that does not matter. A
	// newer one refuses the start: the reviewer would be told of the old one.
	After bson.ObjectID
	// Covers reports whether a verdict at the commit speaks for SHA too; nil when nobody knows.
	Covers func(ctx context.Context, verdictSHA string) (bool, error)
	// Lacking reports whether the release still waits for a review of SHA on this task
	// although a verdict covers it; nil when nobody knows. Not asked when SHA has a verdict itself.
	Lacking func(ctx context.Context) (bool, error)
	// ByCodex: the reviewer is a Codex session, hosted or open.
	ByCodex bool
	// CodexNeeded reports whether SHA is a commit that the ok of no other model accepts; nil when
	// nobody knows. An ok of Codex counts only when it came after that time, zero for any.
	CodexNeeded func(ctx context.Context) (needed bool, after time.Time, err error)
}

// Handoffs keeps the two facts about a task that a claim cannot: who was
// given it and has not taken it yet, and who is reviewing it now. Whoever
// hands out work reads them from here, so a restart or a second orchestrator
// never repeats a hand-out or a review. It is a separate interface from
// Service so the many Service stubs need no new methods.
type Handoffs interface {
	// Assign records that the task waits for a session. Refused with the
	// holder's name while an assignment or a claim is active.
	Assign(ctx context.Context, taskID string, in AssignInput) (*model.Assignment, error)
	// Unassign ends the assignment to sessionID and records it as refused: by the session,
	// or by a person for it. Another session's assignment is left alone, and so is one that
	// replaced the one in t (ErrHandoffChanged): comment was picked for that one.
	Unassign(ctx context.Context, t *model.Task, sessionID string, comment *bson.ObjectID) error
	// Withdraw ends the assignment to sessionID that t was read with, and records no
	// refusal. A later assignment stays, and so does this one when the session
	// acknowledged it since t was read: ErrHandoffChanged. Without one in t: ErrNotAssignedTo.
	Withdraw(ctx context.Context, t *model.Task, sessionID string) error
	// Decline ends the assignment and records it as declined. ErrHandoffChanged when
	// meanwhile it ended, the task was claimed, closed, put on hold or handed over, or a
	// question was asked on it.
	Decline(ctx context.Context, taskID bson.ObjectID, d *model.Decline) error
	// CancelAssignment takes back a, whose message could not be sent. One already gone is
	// not an error, and one that its session has seen stays: the message did arrive.
	CancelAssignment(ctx context.Context, taskID string, a *model.Assignment) error
	// MarkRecalled says that the message of the assignment was taken back and removed.
	MarkRecalled(ctx context.Context, taskID, id bson.ObjectID) error
	// Ended returns the open tasks whose newest ended assignment is younger than
	// model.EndListedFor. projectID empty: every project.
	Ended(ctx context.Context, projectID string) ([]*model.Task, error)
	// RefusingVerdict is the verdict that refuses a review of in.SHA without Again, nil
	// when none does.
	RefusingVerdict(ctx context.Context, taskID string, in *ReviewStartInput) (*model.Comment, error)
	// StartReview records that a commit is being reviewed. Refused with the
	// reviewer's name while another review of the task is active, and with
	// ErrAlreadyReviewed when that commit has a verdict, or the newest one speaks for it.
	StartReview(ctx context.Context, taskID string, in *ReviewStartInput) (*model.ReviewHold, error)
	// EndReview ends exactly the review with this id. ErrReviewNotCurrent
	// when the task has none or another one: a late verdict never ends the
	// review that replaced its own, not even one of the same commit.
	EndReview(ctx context.Context, taskID, reviewID string) error
	// AnswerReview is EndReview by a stored verdict: the commit of the review is
	// kept with that comment in the same write, so no other review of the commit
	// starts in between.
	AnswerReview(ctx context.Context, taskID, reviewID string, verdict bson.ObjectID) error
	// InFlight returns the open tasks with an assignment or a review record,
	// expired ones too: those are what somebody has to look at. projectID ""
	// means every project the caller sees.
	InFlight(ctx context.Context, projectID string) ([]*model.Task, error)
	// Held returns the open tasks of a project somebody has: InFlight and the
	// ones a claim that still runs holds.
	Held(ctx context.Context, projectID string) ([]*model.Task, error)
}

// HandoffStorage is the storage side of Handoffs. The Set methods store only
// when nothing holds the record at now and report whether they did; the
// condition is part of the write, so of two callers one wins.
type HandoffStorage interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*model.Task, error)
	SetAssignment(ctx context.Context, t *model.Task, a *model.Assignment, when *AssignWhen, now time.Time) (bool, error)
	// ClearAssignment ends a while its SeenAt is still the one in a; how is model.EndWithdrawn
	// or model.EndTextSettled. One past its time ends as expired.
	ClearAssignment(ctx context.Context, taskID bson.ObjectID, a *model.Assignment, how string, at time.Time) (bool, error)
	// DropAssignment is ClearAssignment for one whose message was never sent: it leaves no end.
	DropAssignment(ctx context.Context, taskID bson.ObjectID, a *model.Assignment) (bool, error)
	// MarkRecalled marks the assignment or the newest end with this id, see AssignmentEnd.
	MarkRecalled(ctx context.Context, taskID, id bson.ObjectID) error
	FindEnded(ctx context.Context, projectID *bson.ObjectID, since, now time.Time, limit int) ([]*model.Task, error)
	// RefuseAssignment removes the assignment with this id and keeps who refused it, in one write.
	RefuseAssignment(ctx context.Context, taskID, id bson.ObjectID, comment *bson.ObjectID, at time.Time) (bool, error)
	// DeclineAssignment is RefuseAssignment under the conditions of Handoffs.Decline.
	DeclineAssignment(ctx context.Context, taskID bson.ObjectID, d *model.Decline) (bool, error)
	// SetReviewHold stores r only while seen, what the caller judged by, is still the
	// task's VerdictCommit (nil: it has none).
	SetReviewHold(ctx context.Context, taskID bson.ObjectID, r *model.ReviewHold, seen *model.VerdictCommit, now time.Time) (bool, error)
	// ClearReviewHold removes the review with this id; by is the verdict that ended it, nil for none.
	ClearReviewHold(ctx context.Context, taskID, id bson.ObjectID, by *model.VerdictCommit) (bool, error)
	FindInFlight(ctx context.Context, projectID *bson.ObjectID, now time.Time, limit int) ([]*model.Task, error)
	// FindClaimed returns the open tasks of the project claimed at now.
	FindClaimed(ctx context.Context, projectID bson.ObjectID, now time.Time, limit int) ([]*model.Task, error)
}
