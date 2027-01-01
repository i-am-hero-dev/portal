package service

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
)

const (
	// handBudget is the most that the hand-out delays a run, and sayBudget is added for the
	// reasons of what it did not get to.
	handBudget = 20 * time.Second
	sayBudget  = 5 * time.Second
	// oneTask is the part of it that one task can take, so that the others get their turn.
	oneTask = 4
	// handAgain is the next look at a back that no session can get.
	handAgain = 15 * time.Minute
	// handRetry is the next look after an error, and while all sessions are busy.
	handRetry = time.Minute
	// backsWait and reservedWait are on the card while no run starts because of handBacks.
	backsWait    = "a task that a review sent back has nobody, and iamhero could neither hand it out nor write why on the task. It tries again every minute"
	reservedWait = "a task that a review sent back waits for a session that is being given a task right now. iamhero looks again in a minute"
)

// handBacks gives every task that a review sent back and nobody has to a session, or
// writes on the task why none can take it. A run is told of a back once and may pass
// over it, so this does not depend on a run: it reads what is stored, at every look. again is
// when the next one has to be, zero when nothing is left. unsettled is "" when each of them has
// somebody or a reason now, else what the card says. Before that no run may start: it would be
// told of a back that is lost when it passes over it.
func (s *Service) handBacks(ctx context.Context, set *model.Settings, now time.Time, look bson.ObjectID, critical bool) (again time.Time, unsettled string) {
	if s.cfg.HandOuts == nil {
		return again, ""
	}
	log := logctx.L(ctx, s.cfg.Logger).With(zap.String("project_id", set.ProjectID.Hex()))
	budget := s.cfg.HandBudget
	if budget == 0 {
		budget = handBudget
	}
	last, stop := context.WithTimeout(actor.WithOwner(ctx, set.OwnerID), budget+sayBudget)
	defer stop()
	ctx, cancel := context.WithTimeout(last, budget)
	defer cancel()
	backs, err := s.unheld(ctx, set, now)
	if err != nil {
		log.Warn("orchestrator: unheld backs not read", zap.Error(err))
		return now.Add(handRetry), backsWait
	}
	if critical { // a critical task stops the rest: the other backs wait, and are no reason to hold a run
		backs = slices.DeleteFunc(backs, func(u orchestrator.UnheldBack) bool { return u.Task.Priority != taskmodel.PriorityCritical }) //nolint:gocritic // a few
	}
	backs, again, unsettled = s.backsNotPending(ctx, backs, now)
	if len(backs) == 0 {
		return again, unsettled
	}
	h, broken := s.newHanding(ctx, set, now, look)
	if err := s.orderBacks(ctx, backs); err != nil { // the priority and the age order them then
		log.Warn("orchestrator: steps of the backs not read", zap.Error(err))
	}
	for i := range backs {
		u := &backs[i]
		to, err := "", broken
		if err == nil {
			one, done := context.WithTimeout(ctx, budget/oneTask)
			to, err = h.settle(one, u)
			done()
		}
		if errors.Is(err, orchestrator.ErrPending) { // nothing to say: it waits for its earlier message
			again = now.Add(handRetry)
			continue
		}
		if errors.Is(err, errReserved) { // another look is giving it, or that session other work
			again, unsettled = now.Add(handRetry), cmp.Or(unsettled, reservedWait)
			continue
		}
		if err != nil {
			log.Warn("orchestrator: back not handed out", zap.String("task", u.Task.Key), zap.Error(err))
			again = now.Add(handRetry)
			if err = h.out.Say(last, u, broke, reasonText(u, broke)); err != nil {
				log.Warn("orchestrator: a back has neither a session nor a reason", zap.String("task", u.Task.Key), zap.Error(err))
				unsettled = backsWait
			}
			continue
		}
		if to != "" {
			log.Info("orchestrator: back handed out", zap.String("task", u.Task.Key), zap.String("session", to))
		} else if h.busy {
			again = now.Add(handRetry) // the first session that goes free gets it
		} else if again.IsZero() {
			again = now.Add(handAgain)
		}
	}
	return again, unsettled
}

func (s *Service) unheld(ctx context.Context, set *model.Settings, at time.Time) ([]orchestrator.UnheldBack, error) {
	return s.cfg.Events.UnheldBacks(ctx, &orchestrator.StuckQuery{ProjectID: set.ProjectID, ProjectKey: projectKey(set.Goal), Goal: set.Goal, At: at}, set.Sessions)
}

// newHanding reads who can take the backs. It can be used for its order and its reasons
// also after an error.
func (s *Service) newHanding(ctx context.Context, set *model.Settings, now time.Time, look bson.ObjectID) (*handing, error) {
	h := &handing{out: s.cfg.HandOuts, reread: func(ctx context.Context, taskID bson.ObjectID) (*orchestrator.UnheldBack, error) {
		backs, err := s.unheld(ctx, set, s.now())
		for i := range backs {
			if backs[i].Task.ID == taskID {
				return &backs[i], nil
			}
		}
		return nil, err
	}, reserve: func(ctx context.Context, session string) (bool, error) {
		at := s.now()
		return s.cfg.Events.ReserveSession(ctx, session, look, at.Add(reserveFor), at)
	}, fits: func(ctx context.Context, session string, mine bson.ObjectID) error {
		return s.sessionFits(ctx, set, session, mine)
	}, idle: func(ctx context.Context, session string, mine bson.ObjectID) error {
		open, err := s.cfg.HandOuts.Open(ctx, set.ProjectID, []string{session})
		if err == nil && len(open) == 0 { // gone, or its key lost the right: released
			err = errSessionTaken
		}
		if err != nil {
			return err
		}
		return s.isFree(ctx, session, mine)
	}}
	var err error
	if h.able, err = h.out.Able(ctx, set.ProjectID, set.Sessions); err != nil || len(h.able) == 0 {
		return h, err
	}
	h.free, err = s.cfg.Events.Free(ctx, h.able, now)
	return h, err
}
