package handout

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskread"
)

// deliver stores the message of a. Only when the session refuses it, and it is not there from an
// earlier try whose answer was lost, the assignment ends.
func (h *Hands) deliver(ctx context.Context, u *orchestrator.UnheldBack, a *taskmodel.Assignment, text string, pass taskread.Pass) error {
	id, err := bson.ObjectIDFromHex(a.MessageID)
	if err != nil {
		return fmt.Errorf("the message id of the assignment: %w", err)
	}
	if err = h.stillAssigned(ctx, u.Task.ID, a); err != nil {
		return err
	}
	to := agentmsg.WithStep(agentmsg.WithStoreBefore(ctx, a.StoreBefore()), orchestrator.StepOf(id))
	if a.Settle != nil {
		to = agentmsg.WithSettles(to)
	}
	_, err = h.Messages.SendToSessionOnce(to, id, a.SessionID, text, by)
	if err == nil {
		return h.sent(ctx, u, a, id, pass)
	}
	switch m, ferr := h.Stored.FindMessage(ctx, id); {
	case ferr == nil && !m.NeverShown():
		return h.sent(ctx, u, a, id, pass)
	case ferr == nil: // barred or taken back: another one gave this message up
		return h.takeBack(ctx, u.Task.ID, a, orchestrator.ErrTakenMeanwhile.Wrap(err))
	case !refused(ferr):
		return fmt.Errorf("look for the message: %w", ferr)
	}
	if !refused(err) {
		return fmt.Errorf("send the message: %w", err)
	}
	return h.takeBack(ctx, u.Task.ID, a, orchestrator.ErrNotReached.Wrap(err))
}
