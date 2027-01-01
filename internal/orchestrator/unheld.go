package orchestrator

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

var (
	// ErrTakenMeanwhile: the task changed since it was read. Whether somebody has it now, only
	// reading it again tells.
	ErrTakenMeanwhile = errx.Conflict("somebody was faster with this task")
	// ErrNotReached: the session cannot get the message, so it did not get the task either.
	ErrNotReached = errx.Conflict("the session cannot be reached")
	// ErrPending: the message of the task's last assignment can still arrive, so nobody gets it yet.
	ErrPending = errx.Conflict("the last message about this task can still arrive")
)

// UnheldBack is a task that a review sent back and that nobody has.
type UnheldBack struct {
	Task *taskmodel.Task
	// Verdict is the comment with the back, At its time.
	Verdict bson.ObjectID
	At      time.Time
	// Ready is when its date came, its hold or its wait for a deploy ended, or its last dependency or subtask was closed, zero for none.
	Ready time.Time
	// Author is nil when nobody knows who wrote the commit.
	Author *model.Back
	// Tries is how often HandOuts sent this very back to a session.
	Tries map[string]int
	// Refused are the sessions that gave the task away since the back, for work since Asked.
	Refused []string
	// Asked, for work, is the last claim, answer about the text or answer of the owner: a refusal before it was
	// about something else.
	Asked time.Time
	// Unsent: Task.Assignment is of HandOuts and active, and its message was not stored.
	Unsent bool
	// Work: no review sent it back. It can be started and nobody has it, and the look gives
	// it to a free session (NewWork). Verdict and At are then of the time it became free.
	Work bool
	// Conflict: the back is of a merge conflict, no review said it.
	Conflict bool
	// Settle is set when only the text of the work goes out, see SettleOnly.
	Settle *bson.ObjectID
	// Recheck, for a lost message, is asked with the task as read again right
	// before the message is stored: an error stops it.
	Recheck func(ctx context.Context, t *taskmodel.Task) error `bson:"-"`
}

// WorkNote is the note of an assignment of work that nobody had; it tells such an
// assignment from that of a back and from one of a run or a person.
const WorkNote = taskmodel.WorkNote

// NewWork is a task that can be started and that nobody has, as the hand-out takes it.
// Its At is when it became free, and its Verdict an id made of the task and that time:
// every look that sees the task in the same state makes the same one. A session that gave
// the task back since then does not get it.
func NewWork(t *taskmodel.Task) UnheldBack {
	u := UnheldBack{Task: t, At: t.CreatedAt, Work: true, Tries: map[string]int{}}
	u.At = u.FreeAfter()
	u.Verdict = stableID(t.ID, "work", u.At.UTC().Format(time.RFC3339Nano))
	u.Asked = t.TextAskedAt() // the refusal may have waited for an answer
	for i := range t.ClaimStarts {
		if t.ClaimStarts[i].At.After(u.Asked) {
			u.Asked = t.ClaimStarts[i].At
		}
	}
	for i := range t.Refusals {
		if r := &t.Refusals[i]; !r.At.Before(u.Asked) {
			u.Refused = append(u.Refused, r.SessionID)
		}
	}
	return u
}

// FreeAfter names the time in which nobody has the back: it is when a session last got the
// task, or the back itself, or when it could be started again. When that session let go does not matter: a claim that ran out
// can be released later, and that is no new time without a holder.
func (u *UnheldBack) FreeAfter() time.Time {
	t, last := u.Task, u.At
	later := func(at time.Time) {
		if at.After(last) {
			last = at
		}
	}
	for i := range t.ClaimStarts {
		later(t.ClaimStarts[i].At)
	}
	for i := range t.Refusals {
		if r := &t.Refusals[i]; !r.AssignedAt.IsZero() {
			later(r.AssignedAt)
		} else {
			later(r.At)
		}
	}
	if t.Assignment != nil {
		later(t.Assignment.AssignedAt)
	}
	later(u.Ready)
	return last
}

// RefusalsCount is the time after which a refusal is about this back or this step.
func (u *UnheldBack) RefusalsCount() time.Time {
	if u.Asked.After(u.At) {
		return u.Asked
	}
	return u.At
}

// MaxTries is how often one session gets the same back by itself.
const MaxTries = 3

// Can reports whether the session may get this back once more.
func (u *UnheldBack) Can(sessionID string) bool {
	return u.Tries[sessionID] < MaxTries && !slices.Contains(u.Refused, sessionID)
}

// NewMessageID is the id for the message of a new hand-out of this step to the session. It is
// never one of an earlier hand-out: whatever still happens to that message, this one is another.
// The assignment keeps it, so however many send it, it is stored once.
func (u *UnheldBack) NewMessageID(sessionID string) bson.ObjectID {
	id := bson.NewObjectID() // the time it is made, and a counter
	first, _ := u.MessageIDs(sessionID)
	copy(id[idTime:len(id)-idTail], first[idTime:])
	return id
}

// MessageIDs are the range of the ids of this step to the session as they were made before an
// id carried its own time: the messages stored then have no Step and are found by it.
func (u *UnheldBack) MessageIDs(sessionID string) (first, last bson.ObjectID) {
	first = stableID(u.Verdict, "to", sessionID)
	clear(first[len(first)-idTail:])
	last = first
	for i := len(last) - idTail; i < len(last); i++ {
		last[i] = 0xff
	}
	return first, last
}

// StepOf names the step and the session that the message of this id is a try of.
func StepOf(id bson.ObjectID) string { return hex.EncodeToString(id[idTime : len(id)-idTail]) }

// A message id of a hand-out is the time it was made, then the step and the session, then a
// counter that tells their hand-outs apart.
const idTime, idTail = 4, 3

// ReasonID is the id of the comment that says for this reason why nobody gets this back.
func (u *UnheldBack) ReasonID(reason string) bson.ObjectID {
	return stableID(u.Verdict, "reason", reason)
}

// stableID keeps the time part of the verdict, as an id made by the database has one.
func stableID(verdict bson.ObjectID, parts ...string) bson.ObjectID {
	sum := sha256.Sum256([]byte(verdict.Hex() + "\x00" + strings.Join(parts, "\x00")))
	id := verdict
	copy(id[4:], sum[:])
	return id
}

// HandOut is a back that a session gets.
type HandOut struct {
	*UnheldBack
	SessionID string
	For       time.Duration // how long the task waits for the session
	// Check is asked right before the write with the task as it was read: an error stops the
	// hand-out. For work the task was read again, and the write needs it unchanged since.
	Check func(ctx context.Context, t *taskmodel.Task) error
	// After is asked after the assignment was stored and before its message: a
	// claim, a limit or a block that came in meanwhile is seen here, and an error ends the
	// assignment before anything is sent.
	After func(ctx context.Context, t *taskmodel.Task) error
}

// HandOuts gives sessions what a review sent back, as assign_task does. ctx has the tenant
// and the owner of the orchestrator.
type HandOuts interface {
	// Open returns those of the sessions that are known to be open in the project. An
	// error says that some could not be read; the ones that it comes with are open.
	Open(ctx context.Context, projectID bson.ObjectID, sessions []string) ([]string, error)
	// OpenReviewers is Open for sessions that may review; AbleReviewers is Able for them.
	OpenReviewers(ctx context.Context, projectID bson.ObjectID, sessions []string) ([]string, error)
	AbleReviewers(ctx context.Context, projectID bson.ObjectID, sessions []string) ([]string, error)
	// MayReview drops the sessions whose key is known not to allow a review.
	MayReview(ctx context.Context, sessions []string) ([]string, error)
	// Able returns those of the sessions that are open in the project and do not wait for
	// a usage limit.
	Able(ctx context.Context, projectID bson.ObjectID, sessions []string) ([]string, error)
	// MayStart asks whether work, or the step to settle its text, may go to a session at all.
	// ErrTakenMeanwhile: not now, with ErrPending while an earlier message can arrive.
	MayStart(ctx context.Context, t *taskmodel.Task) error
	// Held is ErrPending, within ErrTakenMeanwhile, while the message of the task's last
	// assignment can arrive. It is asked before anything is reserved or written for t.
	Held(ctx context.Context, t *taskmodel.Task) error
	// Give records the assignment and sends the message. ErrPending, ErrTakenMeanwhile and
	// ErrNotReached leave no assignment behind, unless a runner holds the message already. After
	// any other error it may be recorded without its message: the next look sees it as Unsent.
	Give(ctx context.Context, h *HandOut) error
	// Send sends the message of an assignment that is Unsent. ErrTakenMeanwhile: the task
	// does not have that assignment any more. ErrNotReached as in Give.
	Send(ctx context.Context, u *UnheldBack) error
	// Say writes on the task why nobody gets it, once for each reason of one back.
	Say(ctx context.Context, u *UnheldBack, reason, text string) error
	// Decline ends the assignment of any task that its session did not take.
	// ErrTakenMeanwhile: the task changed since it was read, and nothing was written.
	Decline(ctx context.Context, d *Declined) error
}
