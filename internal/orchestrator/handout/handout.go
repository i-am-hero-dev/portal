// Package handout gives sessions the tasks that a review sent back, and work that nobody
// has, without a run: the same record and message as assign_task, with ids that make every
// step safe to repeat.
package handout

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/orchestrator"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/readfirst"
	"iamhero.dev/internal/taskread"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// by is who the task page and the session name for what is done here.
const by = "iamhero"
const note = "came back from review"

// Sessions finds a session with the projects it works in, however old it is, or answers
// agentevent.ErrSessionNotFound. A message to a session is refused by the same row.
type Sessions interface {
	GetSession(ctx context.Context, id string) (*eventmodel.SessionRow, error)
}

// Limits lists the runs whose agent waits for a usage limit.
type Limits interface {
	LimitWaits(ctx context.Context) ([]*runnermodel.Run, error)
}

// Messages sends to a session.
type Messages interface {
	SendToSessionOnce(ctx context.Context, id bson.ObjectID, sessionID, text, by string) (*agentmsg.Message, error)
	Recall(ctx context.Context, id bson.ObjectID) (bool, error) // false: somebody has it
	// GiveUp makes sure the message never arrives, stored or not. False: somebody has it.
	GiveUp(ctx context.Context, id bson.ObjectID, sessionID string) (bool, error)
}

// Stored finds a message that was sent, or answers errx.NotFound.
type Stored interface {
	FindMessage(ctx context.Context, id bson.ObjectID) (*agentmsg.Message, error)
}

// Comments reads and writes the comments of a task. CreateWithID refuses an id that is
// there already with task.ErrCommentExists.
type Comments interface {
	readfirst.Comments
	CreateWithID(ctx context.Context, id bson.ObjectID, taskID, body, commentType string) (*taskmodel.Comment, error)
}

// Hands implements orchestrator.HandOuts.
type Hands struct {
	Sessions    Sessions
	Limits      Limits
	Assignments task.Handoffs
	Messages    Messages
	Stored      Stored
	Tasks       readfirst.Tasks
	Comments    Comments
	Gate        Gate // asked before work goes out; nil = nothing is held for its text
	Hold        task.MessageHold
	Logger      *zap.Logger
}

var _ orchestrator.HandOuts = (*Hands)(nil)

// Give implements orchestrator.HandOuts.
func (h *Hands) Give(ctx context.Context, o *orchestrator.HandOut) error {
	ctx = asIamhero(ctx)
	why := note
	var pass taskread.Pass
	if o.Work {
		why = orchestrator.WorkNote
		err := h.fresh(ctx, o.UnheldBack)
		if err == nil {
			pass, err = h.gate(ctx, o.UnheldBack, o.SessionID)
		}
		if err != nil {
			return err
		}
	}
	text, err := h.text(ctx, o.UnheldBack, o.SessionID)
	if err != nil {
		return err
	}
	when := &task.AssignWhen{Status: o.Task.Status, NotRefusedSince: o.RefusalsCount()}
	if o.Check != nil { // last, right before the write
		if err = o.Check(ctx, o.Task); err != nil {
			return err
		}
	}
	if o.Work && o.Check != nil { // it needs the task as checked
		when.UpdatedAt = &o.Task.UpdatedAt
	}
	// Recorded first, with the id of the message, as assign_task does.
	a, err := h.Assignments.Assign(ctx, o.Task.ID.Hex(), task.AssignInput{
		SessionID: o.SessionID, MessageID: o.NewMessageID(o.SessionID).Hex(), Note: why, Settle: o.Settle, TTL: o.For,
		When: when,
	})
	if errors.Is(err, task.ErrMessagePending) {
		return orchestrator.ErrPending.Wrap(err)
	}
	if refused(err) {
		return orchestrator.ErrTakenMeanwhile.Wrap(err)
	}
	if err != nil {
		return fmt.Errorf("record the assignment: %w", err)
	}
	if o.After != nil {
		if err = h.after(ctx, o, a); err != nil {
			return err
		}
	}
	return h.deliver(ctx, o.UnheldBack, a, text, pass)
}

// Send implements orchestrator.HandOuts.
func (h *Hands) Send(ctx context.Context, u *orchestrator.UnheldBack) error {
	ctx = asIamhero(ctx)
	u.Settle = u.Task.Assignment.Settle
	text, err := h.text(ctx, u, u.Task.Assignment.SessionID)
	if err != nil {
		return err
	}
	// Read right before: the session may have given it away, or the time ran out.
	now, err := h.Tasks.GetByID(ctx, u.Task.ID.Hex())
	if refused(err) {
		return orchestrator.ErrTakenMeanwhile.Wrap(err)
	}
	if err != nil {
		return fmt.Errorf("read the assignment again: %w", err)
	}
	if at := utc.Now(); !now.Assignment.ActiveAt(at) || now.Assignment.ID != u.Task.Assignment.ID || now.Claim.ActiveAt(at) {
		return orchestrator.ErrTakenMeanwhile
	}
	var pass taskread.Pass
	if u.Recheck != nil {
		stop := u.Recheck(ctx, now)
		if stop == nil {
			pass, stop = h.sameStep(ctx, u.Work, now)
		}
		if stop != nil {
			if !errors.Is(stop, orchestrator.ErrTakenMeanwhile) {
				return stop // could not be checked: the assignment stays for the next try
			}
			return h.takeBack(ctx, now.ID, now.Assignment, stop)
		}
	}
	return h.deliver(ctx, u, u.Task.Assignment, text, pass)
}

// Say implements orchestrator.HandOuts.
func (h *Hands) Say(ctx context.Context, u *orchestrator.UnheldBack, reason, text string) error {
	_, err := h.Comments.CreateWithID(asIamhero(ctx), u.ReasonID(reason), u.Task.ID.Hex(), text, taskmodel.CommentSystem)
	if err != nil && !errors.Is(err, task.ErrCommentExists) {
		return fmt.Errorf("write why nobody gets the task: %w", err)
	}
	return nil
}

// Decline implements orchestrator.HandOuts.
func (h *Hands) Decline(ctx context.Context, d *orchestrator.Declined) error {
	err := h.Assignments.Decline(asIamhero(ctx), d.TaskID, &d.Decline)
	if refused(err) {
		return orchestrator.ErrTakenMeanwhile.Wrap(err)
	}
	if err != nil {
		return fmt.Errorf("end the declined assignment: %w", err)
	}
	return nil
}

// refused: the other side answered no, so nothing was stored.
func refused(err error) bool {
	var e *errx.Error
	return errors.As(err, &e) && e.Kind() != errx.KindInternal
}
