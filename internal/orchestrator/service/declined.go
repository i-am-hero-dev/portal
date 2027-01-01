package service

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
)

const (
	// declinedAfter is how long a session that saw its assignment may do nothing before the
	// task is free for others.
	declinedAfter = 10 * time.Minute
	// declineBudget is the most that this delays a run.
	declineBudget = 10 * time.Second
)

// endDeclined ends the assignments whose session saw the task, stopped and did not take
// it. It returns when to look again, zero for no reason to. An error keeps no run from starting:
// the assignment stays and is looked at again.
func (s *Service) endDeclined(ctx context.Context, set *model.Settings, now time.Time) time.Time {
	if s.cfg.HandOuts == nil {
		return time.Time{}
	}
	log := logctx.L(ctx, s.cfg.Logger).With(zap.String("project_id", set.ProjectID.Hex()))
	ctx, cancel := context.WithTimeout(actor.WithOwner(ctx, set.OwnerID), declineBudget)
	defer cancel()
	declined, again, err := s.cfg.Events.Declined(ctx, set.ProjectID, declinedAfter, now)
	if err != nil {
		log.Warn("orchestrator: declined assignments not read", zap.Error(err))
		return now.Add(handRetry)
	}
	soon := func(at time.Time) {
		if again.IsZero() || at.Before(again) {
			again = at
		}
	}
	for i := range declined {
		d := &declined[i]
		switch err = s.cfg.HandOuts.Decline(ctx, d); {
		case errors.Is(err, orchestrator.ErrTakenMeanwhile):
			soon(now.Add(handRetry)) // it may be a new question, or still nobody
		case err != nil:
			log.Warn("orchestrator: declined assignment not ended", zap.String("task", d.TaskKey), zap.Error(err))
			soon(now.Add(handRetry))
		default:
			log.Info("orchestrator: assignment declined", zap.String("task", d.TaskKey), zap.String("session", d.SessionID))
			soon(now.Add(settle + time.Second)) // then it can be read as an event
		}
	}
	return again
}

// Silent is nil when a run may give the session a task.
func (s *Service) Silent(ctx context.Context, sessionID string) (*orchestrator.Silence, error) {
	all, err := s.SilentOf(ctx, []string{sessionID})
	return all[sessionID], err
}

// SilentOf holds those of the sessions that a run may give no task.
func (s *Service) SilentOf(ctx context.Context, sessionIDs []string) (map[string]*orchestrator.Silence, error) {
	return s.cfg.Events.Silent(ctx, sessionIDs, s.now())
}

// AtWork says which of the sessions are on something else than the tasks they were handed.
func (s *Service) AtWork(ctx context.Context, sessions []string, handed []bson.ObjectID) (map[string]bool, error) {
	return s.cfg.Facts.AtWork(ctx, sessions, handed, s.now())
}
