package service

import (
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

// handWork gives each free session the first task that can be started and that nobody has,
// reading what is stored at every look. unsure: critical is true only to be safe.
// The assignment and the message are conditional, so two looks give a task once.
func (s *Service) handWork(ctx context.Context, set *model.Settings, now time.Time, look bson.ObjectID, critical, unsure bool, c *candidates) (again time.Time) {
	if s.cfg.HandOuts == nil {
		return again
	}
	log := logctx.L(ctx, s.cfg.Logger).With(zap.String("project_id", set.ProjectID.Hex()))
	budget := s.cfg.HandBudget
	if budget == 0 {
		budget = handBudget
	}
	ctx, cancel := context.WithTimeout(actor.WithOwner(ctx, set.OwnerID), budget)
	defer cancel()
	failed := func(what string, err error) time.Time {
		log.Warn("orchestrator: work not handed out", zap.String("step", what), zap.Error(err))
		return now.Add(handRetry)
	}
	freed, err := s.sendUnsent(ctx, set, now, critical, unsure)
	if err != nil {
		again = failed("send a lost message", err)
	}
	c.read, c.scan.done = c.read && !freed, c.scan.done && !freed
	if set.HandOut == model.HandOutOff {
		return again
	}
	// Read before the sessions: a task that waits for its message is due again whoever is free.
	tasks, steps, err := s.read(ctx, set, now, critical, c)
	if err != nil {
		return failed("read the tasks", err)
	}
	tasks, pending := s.notPending(ctx, tasks, now, failed)
	again = sooner(again, pending)
	free, err := s.freeSessions(ctx, set, now)
	if err != nil || len(free) == 0 {
		if err != nil {
			again = failed("read the free sessions", err)
		}
		return again
	}
	tasks, held, err := s.withinLimit(ctx, set, tasks, steps)
	if err != nil {
		again = failed("count the open pull requests", err)
	}
	if held {
		again = sooner(again, now.Add(handRetry))
	}
	return sooner(again, s.giveEach(ctx, set, now, look, tasks, free))
}

// giveEach gives the tasks to the free sessions, in the order of the tasks.
func (s *Service) giveEach(ctx context.Context, set *model.Settings, now time.Time, look bson.ObjectID, tasks []taskmodel.Task, free []string) (again time.Time) {
	log := logctx.L(ctx, s.cfg.Logger).With(zap.String("project_id", set.ProjectID.Hex()))
	for i := 0; i < len(tasks) && len(free) > 0 && ctx.Err() == nil; i++ {
		to, gone, err := s.giveWork(ctx, set, look, &tasks[i], free)
		for _, id := range append(gone, to) {
			free = without(free, id)
		}
		switch {
		case errors.Is(err, orchestrator.ErrPending):
			again = now.Add(handRetry)
		case errors.Is(err, orchestrator.ErrTakenMeanwhile): // somebody has it: the next task
		case err != nil:
			log.Warn("orchestrator: work not handed out", zap.String("step", "give "+tasks[i].Key), zap.Error(err))
			again = now.Add(handRetry)
		case to != "":
			log.Info("orchestrator: work handed out", zap.String("task", tasks[i].Key), zap.String("session", to))
		}
	}
	return again
}

// freeSessions are the sessions for tasks that can be reached and have nothing to do.
func (s *Service) freeSessions(ctx context.Context, set *model.Settings, now time.Time) ([]string, error) {
	able, err := s.cfg.HandOuts.Able(ctx, set.ProjectID, set.Sessions)
	if err != nil || len(able) == 0 {
		return nil, err
	}
	free, err := s.cfg.Events.Free(ctx, able, now)
	if err != nil || len(free) == 0 {
		return nil, err
	}
	paused, err := s.cfg.Events.Paused(ctx, free, now)
	for _, id := range paused {
		free = without(free, id)
	}
	return free, err
}

// work is what can be handed out, in order, with the step of each. While a step of a critical
// task has nobody, only critical ones.
func (s *Service) work(ctx context.Context, set *model.Settings, now time.Time, critical bool, c *candidates) ([]taskmodel.Task, map[bson.ObjectID]orchestrator.Step, error) {
	tasks, err := s.scanned(ctx, set.ProjectID, now, &c.scan)
	if err == nil && set.HandOut == model.HandOutGoal {
		var goal map[bson.ObjectID]bool
		goal, err = s.cfg.Events.Subtree(ctx, set.ProjectID, set.Goal)
		tasks = slices.DeleteFunc(tasks, func(t taskmodel.Task) bool { return !goal[t.ID] }) //nolint:gocritic // a few
	}
	if critical {
		tasks = slices.DeleteFunc(tasks, func(t taskmodel.Task) bool { return t.Priority != taskmodel.PriorityCritical }) //nolint:gocritic // a few
	}
	if err != nil || len(tasks) == 0 {
		return nil, nil, err
	}
	of := make([]*taskmodel.Task, len(tasks))
	for i := range tasks {
		of[i] = &tasks[i]
	}
	stored, err := s.cfg.Events.Steps(ctx, of)
	if err != nil {
		return nil, nil, err
	}
	steps := make(map[bson.ObjectID]orchestrator.Step, len(tasks))
	for i := range tasks {
		steps[tasks[i].ID] = workStep(stored[tasks[i].ID])
	}
	slices.SortStableFunc(tasks, func(a, b taskmodel.Task) int { //nolint:gocritic // the signature of SortFunc
		return compareWork(steps[a.ID], steps[b.ID], &a, &b)
	})
	return tasks, steps, nil
}

// reserveFor is how long a session is kept for one hand-out: longer than a look takes.
const reserveFor = time.Minute

// endLook gives back the sessions that the look kept. When that fails they are free again
// after reserveFor.
func (s *Service) endLook(ctx context.Context, set *model.Settings, look bson.ObjectID) {
	if s.cfg.HandOuts == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sayBudget)
	defer cancel()
	if err := s.cfg.Events.EndLook(ctx, set.Sessions, look); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("orchestrator: sessions stay reserved for a minute", zap.String("project_id", set.ProjectID.Hex()), zap.Error(err))
	}
}

// sooner is the earlier of two times when a look is due; zero means none is.
func sooner(a, b time.Time) time.Time {
	if a.IsZero() || (!b.IsZero() && b.Before(a)) {
		return b
	}
	return a
}

// earlier is the earlier of two times.
func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// criticalOpen is read once per look, before the backs and the work: while a step of a critical
// task has nobody, nothing else goes out. When it cannot be read, nothing but critical
// work goes out either: the next look reads it again.
func (s *Service) criticalOpen(ctx context.Context, set *model.Settings, now time.Time, c *candidates) (open bool, again time.Time) {
	if s.cfg.HandOuts == nil {
		return false, again
	}
	step, err := s.cfg.Events.CriticalOpen(actor.WithOwner(ctx, set.OwnerID), set.ProjectID, now, s.startable(set, &c.scan))
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("orchestrator: critical tasks not read", zap.String("project_id", set.ProjectID.Hex()), zap.Error(err))
		return true, now.Add(handRetry)
	}
	return step != nil, again
}
