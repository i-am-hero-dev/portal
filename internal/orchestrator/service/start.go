package service

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/logctx"
)

// MayStart returns nil when a run of the role may start in the project now, or
// the error that says why not. The owner is told when a budget of the day is
// nearly or wholly used, once a day.
//
// It does not reserve a place: what keeps two starts of the same moment apart
// is the slot of the run (StartOwn, StartExecutor).
func (s *Service) MayStart(ctx context.Context, projectID bson.ObjectID, role model.Role) error {
	_, err := s.stateToStart(ctx, projectID, role)
	return err
}

func (s *Service) stateToStart(ctx context.Context, projectID bson.ObjectID, role model.Role) (*orchestrator.State, error) {
	st, err := s.State(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if err = s.refusal(ctx, st); err != nil {
		return nil, err
	}
	if role == model.RoleOrchestrator {
		if st.Running != nil {
			s.watch(ctx, st.Session)
			return nil, running(st.Running)
		}
		return st, nil
	}
	if limit := st.Settings.Executors; st.Executors >= limit {
		return nil, tooMany(limit)
	}
	return st, nil
}

// MayRun returns nil while the orchestrator is on, not paused and within its
// limit of the day: a run that waited for its machine is asked again.
func (s *Service) MayRun(ctx context.Context, projectID bson.ObjectID) error {
	st, err := s.State(ctx, projectID)
	if err != nil {
		return err
	}
	return s.refusal(ctx, st)
}

func (s *Service) refusal(ctx context.Context, st *orchestrator.State) error {
	s.tellOrLook(ctx, st)
	switch st.Status {
	case orchestrator.StatusOff:
		return orchestrator.ErrOff
	case orchestrator.StatusPaused:
		return orchestrator.ErrPaused
	case orchestrator.StatusLimit:
		return orchestrator.ErrLimit
	}
	return nil
}

// watch is for the run a crash left without its workflow: the next start mends
// it. A failure changes nothing for the caller, the start is refused anyway.
// It returns true when the turn of the run hung and the run is over now.
func (s *Service) watch(ctx context.Context, r *model.Run) (closed bool) {
	if s.cfg.Own == nil {
		return false
	}
	closed, err := s.cfg.Own.Watch(ctx, r.RunID)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("orchestrator: watching the live run failed", zap.String("run", r.RunID.Hex()), zap.Error(err))
	}
	return closed
}

// watchTurn is watch for a session with an open turn, and says when to look again: at
// once after a close, for the next run gets what this one was started for.
func (s *Service) watchTurn(ctx context.Context, r *model.Run, now time.Time) Next {
	if s.watch(ctx, r) {
		return Next{At: now}
	}
	return Next{At: now.Add(turnLook)}
}

// running names the live run in the refusal of a second one.
func running(r *model.Run) error {
	return fmt.Errorf("%w: run %s, started %s", orchestrator.ErrRunning, r.RunID.Hex(), r.At.UTC().Format("2006-01-02 15:04 UTC"))
}

func tooMany(limit int) error {
	return fmt.Errorf("%w (the limit of the project is %d)", orchestrator.ErrExecutors, limit)
}

// Started records a run the orchestrator is responsible for, so that it counts
// in the limits.
func (s *Service) Started(ctx context.Context, r *model.Run) error {
	if r.At.IsZero() {
		r.At = s.now()
	}
	if err := s.cfg.Store.AddRun(ctx, r); err != nil {
		return err
	}
	s.changed(ctx, r.ProjectID)
	return nil
}
