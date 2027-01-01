package service

import (
	"context"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Back is what is known of a task that a review sent back; nil when none did. Without a
// session nobody knows whose commit it was, so there is no author to wait for.
func (s *Service) Back(ctx context.Context, t *taskmodel.Task) (*model.Back, error) {
	listed, err := s.TaskSessions(ctx, t.ProjectID)
	if err != nil {
		return nil, err
	}
	return s.BackAmong(ctx, t, listed)
}

// BackAmong is Back for a caller that has read the sessions listed for tasks, so that one
// answer rests on one reading of the settings.
func (s *Service) BackAmong(ctx context.Context, t *taskmodel.Task, listed []string) (*model.Back, error) {
	backs, err := s.cfg.Events.Backs(ctx, []bson.ObjectID{t.ID}, listed, s.now())
	if err != nil {
		return nil, err
	}
	b := backs[t.ID]
	if b == nil {
		if sent, serr := s.cfg.Events.SentBack(ctx, t); serr != nil || !sent {
			return nil, serr
		}
		return &model.Back{State: model.AuthorGone}, nil
	}
	// One that works in another project now would be refused the task.
	open, err := s.awake(ctx, t.ProjectID)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(open, func(o orchestrator.Session) bool { return o.ID == b.SessionID }) {
		b.State = model.AuthorGone
	}
	return b, nil
}

// CanTake reports whether the session is open in the project of t and has no other work
// than t.
func (s *Service) CanTake(ctx context.Context, t *taskmodel.Task, sessionID string) (bool, error) {
	open, err := s.awake(ctx, t.ProjectID)
	if err != nil || !slices.ContainsFunc(open, func(o orchestrator.Session) bool { return o.ID == sessionID }) {
		return false, err
	}
	free, err := s.cfg.Events.FreeBut(ctx, []string{sessionID}, t.ID, s.now())
	return len(free) == 1, err
}

// MayWithdraw says whether a run may take the task away from the session it waits for.
func (s *Service) MayWithdraw(ctx context.Context, t *taskmodel.Task) error {
	a, now := t.Assignment, s.now()
	if !a.ActiveAt(now) {
		return nil
	}
	listed, err := s.TaskSessions(ctx, t.ProjectID)
	if err != nil {
		return err
	}
	seen, err := s.cfg.Events.Seen(ctx, a, listed, now)
	if err != nil {
		return err
	}
	if seen {
		return orchestrator.ErrSeen
	}
	b, err := s.Back(ctx, t)
	if err != nil {
		return err
	}
	if b.AuthorFirst() && b.SessionID == a.SessionID {
		return orchestrator.ErrAuthorWaits.Wrap(fmt.Errorf("%s stays there while that session is free", t.Key))
	}
	return nil
}
