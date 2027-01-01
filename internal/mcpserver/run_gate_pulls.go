package mcpserver

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	orchmodel "iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// newStart is what the gates knew of the work before it went out.
type newStart struct {
	back   *orchmodel.Back
	settle *bson.ObjectID
}

// mayStartNew holds a run of the orchestrator to the limit of open pull requests. A back
// and a text to settle are no new start; the rest the service tells.
func (s *Server) mayStartNew(ctx context.Context, t *taskmodel.Task, n newStart) error {
	if s.orchestrators == nil || !isOrchestrator(ctx) || n.back != nil || n.settle != nil {
		return nil
	}
	return s.orchestrators.MayStartNew(ctx, t)
}

// stillGoesOut is asked before the message of an assignment is stored, and once more after
// it. The count is read the first time only: a stored message stays.
func (s *Server) stillGoesOut(t *taskmodel.Task, a *taskmodel.Assignment, n newStart) func(context.Context) error {
	counted := false
	return func(ctx context.Context) error {
		if err := s.stillAssigned(ctx, t.ID, a); err != nil || counted {
			return err
		}
		counted = true
		if err := s.mayStillStart(ctx, t.ID, a.SessionID, n); err != nil {
			return err
		}
		return s.stillAssigned(ctx, t.ID, a) // the reads above take a while
	}
}

// mayStillStart is mayStartNew of the task as it is now: its priority or its back may differ,
// and a back that came up meanwhile goes to its free author first, as at the first look.
func (s *Server) mayStillStart(ctx context.Context, taskID bson.ObjectID, sessionID string, n newStart) error {
	if s.orchestrators == nil || !isOrchestrator(ctx) {
		return nil
	}
	t, err := s.cfg.Tasks.GetByID(ctx, taskID.Hex())
	if err != nil {
		return err
	}
	switch {
	case n.settle != nil:
	case n.back == nil: // its rules were not asked yet
		n.back, err = s.authorFirst(ctx, t, sessionID)
	default: // it may have lapsed
		n.back, err = s.orchestrators.Back(ctx, t)
	}
	if err != nil {
		return err
	}
	return s.mayStartNew(ctx, t, n)
}
