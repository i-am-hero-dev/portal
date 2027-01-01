package service

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// giveWork gives t to the first free session that may have it. It reserves and reads both again
// right before the write. A session that is not free or cannot be reached is returned in gone.
func (s *Service) giveWork(ctx context.Context, set *model.Settings, look bson.ObjectID, t *taskmodel.Task, free []string) (to string, gone []string, err error) {
	u := orchestrator.NewWork(t)
	if err = s.cfg.HandOuts.MayStart(ctx, t); err != nil {
		return "", nil, err // no session is reserved for it
	}
	for _, id := range free {
		if !u.Can(id) {
			continue
		}
		at := s.now()
		took, err := s.cfg.Events.ReserveSession(ctx, id, look, at.Add(reserveFor), at)
		if err != nil {
			return "", gone, err
		}
		if !took {
			gone = append(gone, id)
			continue
		}
		check := func(ctx context.Context, fresh *taskmodel.Task) error {
			if err := s.stillFits(ctx, set, id, fresh, bson.ObjectID{}); err != nil {
				return err
			}
			if u.Settle == nil {
				if err := s.underLimit(ctx, set, fresh); err != nil {
					return err
				}
			}
			return s.notPaused(ctx, id) // last: a session seen free has stored its refusal
		}
		after := func(ctx context.Context, fresh *taskmodel.Task) error {
			err := s.stillFits(ctx, set, id, fresh, fresh.ID)
			if err != nil || u.Settle != nil {
				return err
			}
			err = s.underLimit(ctx, set, fresh)
			if err != nil && !errors.Is(err, orchestrator.ErrTakenMeanwhile) {
				return fmt.Errorf("%w: %w", orchestrator.ErrHeld, err)
			}
			return err
		}
		err = s.cfg.HandOuts.Give(ctx, &orchestrator.HandOut{UnheldBack: &u, SessionID: id, For: freeFor, Check: check, After: after})
		switch {
		case errors.Is(err, orchestrator.ErrNotThisSession): // it read the text: the next session
			continue
		case errors.Is(err, errSessionTaken), errors.Is(err, orchestrator.ErrNotReached):
			gone = append(gone, id)
			continue
		case err != nil: // also when the assignment may be stored: the next Free of this look sees it
			return "", gone, err
		}
		return id, gone, nil
	}
	return "", gone, nil
}

// errSessionTaken: the session is no longer free or able; the task may go to another one.
var errSessionTaken = errors.New("the session took other work or waits for a limit")

// stillFits is the last check before the write: the session can take a task and the task,
// as read again, can be started.
// mine is the task whose own assignment does not make the session busy: zero before the write.
func (s *Service) stillFits(ctx context.Context, set *model.Settings, session string, t *taskmodel.Task, mine bson.ObjectID) error {
	// A task, or one above it, may have been moved out of the goal since the look read it.
	if err := s.mayGet(ctx, set, t); err != nil {
		return err
	}
	if err := s.sessionFits(ctx, set, session, mine); err != nil {
		return err
	}
	ready, err := s.cfg.Events.ReadyNow(ctx, t, s.now())
	if err == nil && !ready {
		err = orchestrator.ErrTakenMeanwhile // the task, not the session: the next task
	}
	return err
}

// sessionFits is nil while the session is open, waits for no usage limit and is free, but for
// the task mine.
func (s *Service) sessionFits(ctx context.Context, set *model.Settings, session string, mine bson.ObjectID) error {
	able, err := s.cfg.HandOuts.Able(ctx, set.ProjectID, []string{session})
	if err != nil {
		return err
	}
	if len(able) == 0 {
		return errSessionTaken
	}
	return s.isFree(ctx, session, mine)
}

// isFree is nil while the session has no other work than mine.
func (s *Service) isFree(ctx context.Context, session string, mine bson.ObjectID) error {
	free, err := s.cfg.Events.FreeBut(ctx, []string{session}, mine, s.now())
	if err == nil && len(free) == 0 {
		err = errSessionTaken
	}
	return err
}
