package service

import (
	"bytes"
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// RequestWork records that the session can take this many more tasks now, and wakes an
// orchestrator that lists it for tasks: one of them, because each would give it as many. The
// next request goes to the next one. It is refused when there is none, with the reason: the
// session would wait for nobody.
func (s *Service) RequestWork(ctx context.Context, sessionID string, slots int) (*orchestrator.Asked, error) {
	if s.cfg.Asks == nil {
		return nil, errx.Conflict("this server takes no requests for work")
	}
	if slots < 1 || slots > orchestrator.MaxSlots {
		return nil, errx.Validation("slots is how many more tasks you can take now, 1 to 5")
	}
	using, err := s.cfg.Asks.Using(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	able := slices.DeleteFunc(slices.Clone(using), func(set model.Settings) bool { //nolint:gocritic // read by value
		return !set.On || set.Paused || !slices.Contains(set.Sessions, sessionID)
	})
	if len(able) == 0 {
		return nil, errx.Conflict("nothing was queued: " + noOrchestrator(using, sessionID))
	}
	slices.SortFunc(able, func(a, b model.Settings) int { return bytes.Compare(a.ProjectID[:], b.ProjectID[:]) }) //nolint:gocritic // sorted by value
	at := s.now()
	old, err := s.cfg.Asks.Last(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	a, err := s.standing(ctx, old, able, at)
	if err != nil {
		return nil, err
	}
	if a == nil {
		if a, err = s.cfg.Asks.Put(ctx, old, &model.Ask{ProjectID: after(old, able), SessionID: sessionID, Slots: slots, At: at}); err != nil {
			return nil, err
		}
	}
	s.nudge(ctx, a.ProjectID, nil) // also for an earlier one: its nudge may be lost
	logctx.L(ctx, s.cfg.Logger).Info("orchestrator: a session asks for work", zap.String("project_id", a.ProjectID.Hex()), zap.String("session", sessionID), zap.Int("slots", a.Slots))
	out := &orchestrator.Asked{Slots: a.Slots, At: a.At, Earlier: !a.At.Equal(at)}
	if i := indexOf(able, a.ProjectID); i >= 0 {
		out.ProjectKey = projectKey(able[i].Goal)
	}
	return out, nil
}

// standing returns old while it is in force: it is not older than AskAgain, brought no task,
// and a run was told of it or the next look still reads it. Else a session that was off the
// list for a while would wait for an answer to an ask that nobody reads any more.
func (s *Service) standing(ctx context.Context, old *model.Ask, able []model.Settings, at time.Time) (*model.Ask, error) {
	if old == nil || !at.Before(old.At.Add(orchestrator.AskAgain)) {
		return nil, nil //nolint:nilnil // none is in force
	}
	i := indexOf(able, old.ProjectID)
	if i < 0 {
		return nil, nil //nolint:nilnil // none is in force
	}
	refused, err := s.cfg.Asks.Refused(ctx, old)
	if err != nil || refused {
		return nil, err
	}
	got, err := s.cfg.Asks.Got(ctx, old, at)
	if err != nil || got > 0 {
		return nil, err
	}
	l, err := s.lately(ctx, &able[i])
	if err != nil {
		return nil, err
	}
	if !old.At.Before(l.since) {
		return old, nil
	}
	told, err := s.cfg.Asks.Told(ctx, old)
	if err != nil || !told {
		return nil, err
	}
	return old, nil
}

// after is the project whose turn it is: the one after that of the old ask.
func after(old *model.Ask, able []model.Settings) bson.ObjectID {
	if old != nil {
		for i := range able {
			if bytes.Compare(able[i].ProjectID[:], old.ProjectID[:]) > 0 {
				return able[i].ProjectID
			}
		}
	}
	return able[0].ProjectID
}

func indexOf(sets []model.Settings, project bson.ObjectID) int {
	return slices.IndexFunc(sets, func(set model.Settings) bool { return set.ProjectID == project }) //nolint:gocritic // read by value
}

// noOrchestrator says why nobody gives the session work.
func noOrchestrator(using []model.Settings, sessionID string) string {
	const self = " Take a task yourself: list_tasks with view available and unclaimed true."
	for i := range using {
		switch set := &using[i]; {
		case !slices.Contains(set.Sessions, sessionID):
		case !set.On:
			return "the orchestrator of " + projectKey(set.Goal) + " is off." + self
		case set.Paused:
			return "the orchestrator of " + projectKey(set.Goal) + " is paused by the owner." + self
		}
	}
	if len(using) > 0 {
		return "the orchestrator uses this session only for reviews, and they come by themselves."
	}
	return "no orchestrator lists this session for tasks; the owner adds it in the orchestrator settings of the project." + self
}
