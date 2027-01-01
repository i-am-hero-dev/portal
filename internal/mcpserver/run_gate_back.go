package mcpserver

import (
	"context"
	"errors"

	"iamhero.dev/internal/orchestrator"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// authorFirst returns the back that the task waits for, nil without one. It refuses
// an orchestrator run that gives such a task to another session, or with "" to a new
// run, while its author is free: a new one reads everything again and does not know why the
// author chose what it chose. A session that is busy does not get it either, also the author:
// the back would wait behind its other work. Any other caller is not limited.
func (s *Server) authorFirst(ctx context.Context, t *taskmodel.Task, sessionID string) (*orchmodel.Back, error) {
	if s.orchestrators == nil {
		return nil, nil //nolint:nilnil // nobody knows
	}
	b, err := s.orchestrators.Back(ctx, t)
	if err != nil || b == nil || !isOrchestrator(ctx) {
		return b, err
	}
	if b.AuthorFirst() && b.SessionID != sessionID && s.limitState(ctx, b.SessionID) == "" { // at a limit it waits for hours and takes no work
		silent, err := s.orchestrators.Silent(ctx, b.SessionID)
		if err != nil {
			return nil, err
		}
		if silent == nil { // a silent author would read nothing: the back may go elsewhere
			return nil, errx.Conflict("nothing was handed out: a review sent " + t.Key + " back, and session " + b.SessionID + ", which wrote the commit, is free. Assign it there.")
		}
	}
	if sessionID == "" {
		return b, nil
	}
	if err = s.notQueued(ctx, t, sessionID); err != nil {
		return nil, err
	}
	return b, nil
}

// notQueued refuses a session that has other work than t, which a review sent back.
func (s *Server) notQueued(ctx context.Context, t *taskmodel.Task, sessionID string) error {
	can, err := s.orchestrators.CanTake(ctx, t, sessionID)
	if err != nil {
		return err
	}
	if !can {
		return errx.Conflict("nothing was handed out: a review sent " + t.Key + " back, and session " + sessionID + " is not free. A back does not wait behind other work: give it to a free session, or leave it, and iamhero gives it to the first one that is free.")
	}
	return nil
}

// withdraw ends the assignment of t to the session. A run takes back only what
// was checked, as it was then; anybody else refuses it for the session.
func (s *Server) withdraw(ctx context.Context, t *taskmodel.Task, sessionID string) error {
	if !isOrchestrator(ctx) {
		comment, err := s.saidByRefuser(ctx, t, sessionID)
		if err != nil {
			return err
		}
		return s.cfg.Handoffs.Unassign(ctx, t, sessionID, comment)
	}
	if err := s.checkWithdraw(ctx, t); err != nil {
		return err
	}
	return s.cfg.Handoffs.Withdraw(ctx, t, sessionID)
}

// checkWithdraw keeps an orchestrator run from moving a task that its session knows of.
func (s *Server) checkWithdraw(ctx context.Context, t *taskmodel.Task) error {
	if s.orchestrators == nil {
		return nil
	}
	err := s.orchestrators.MayWithdraw(ctx, t)
	if errors.Is(err, orchestrator.ErrAuthorWaits) && s.limitState(ctx, t.Assignment.SessionID) != "" {
		return nil // the author waits for hours
	}
	return err
}
