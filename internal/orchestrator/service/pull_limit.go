package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

func pullLimit(set *model.Settings) int { return pullsPerSession * len(set.Sessions) }

// heldByLimit says whether the limit of open pull requests holds t at all: not a critical task
// and not one that is approved, has an open pull request with a back, or has a text to settle.
func (s *Service) heldByLimit(ctx context.Context, t *taskmodel.Task) (bool, error) {
	if t.Priority == taskmodel.PriorityCritical {
		return false, nil
	}
	steps, err := s.cfg.Events.Steps(ctx, []*taskmodel.Task{t})
	if err != nil {
		return false, fmt.Errorf("read the next step of %s: %w", t.Key, err)
	}
	return workStep(steps[t.ID]) == orchestrator.StepStart, nil
}

func (s *Service) openPulls(ctx context.Context, projectID bson.ObjectID) (int, error) {
	n, err := s.cfg.Events.OpenPulls(ctx, projectID)
	if err != nil {
		return 0, fmt.Errorf("count the open pull requests: %w", err)
	}
	return n, nil
}

// underLimit is nil while the task may go out, ErrTakenMeanwhile at the limit.
func (s *Service) underLimit(ctx context.Context, set *model.Settings, t *taskmodel.Task) error {
	held, err := s.heldByLimit(ctx, t)
	if err != nil || !held {
		return err
	}
	n, err := s.openPulls(ctx, set.ProjectID)
	if err == nil && n >= pullLimit(set) {
		return orchestrator.ErrTakenMeanwhile
	}
	return err
}

// MayStartNew refuses a run that starts t, a task to start, while the open pull requests of
// its project are at the limit or cannot be counted. The caller leaves out backs and texts.
func (s *Service) MayStartNew(ctx context.Context, t *taskmodel.Task) error {
	held, err := s.heldByLimit(ctx, t)
	if err != nil {
		return errx.Conflict(fmt.Sprintf("nothing was started: the next step of %s cannot be read, so the limit of open pull requests cannot be applied. Try again; a critical task may go.", t.Key)).Wrap(err)
	}
	if !held {
		return nil
	}
	set, err := s.cfg.Store.Get(ctx, t.ProjectID)
	if err != nil {
		return fmt.Errorf("read the settings of the orchestrator: %w", err)
	}
	if len(set.Sessions) == 0 {
		return s.refuseUnlisted(ctx, t, "")
	}
	n, err := s.openPulls(ctx, t.ProjectID)
	switch {
	case err != nil:
		return errx.Conflict(fmt.Sprintf("nothing was started: the open pull requests of the project cannot be counted, and its limit is %d. %s waits; a critical task, a back or a text may go.", pullLimit(set), t.Key)).Wrap(err)
	case n >= pullLimit(set):
		return errx.Conflict(fmt.Sprintf("nothing was started: the project has %d open pull requests, the limit is %d (two for each session listed for tasks). %s waits; finish open pull requests first.", n, pullLimit(set), t.Key))
	}
	return nil
}

// MayStartNewUnlisted is MayStartNew for a caller that saw no listed session: the limit is 0,
// whatever the settings say by now, so one answer does not contradict itself.
func (s *Service) MayStartNewUnlisted(ctx context.Context, t *taskmodel.Task) error {
	held, err := s.heldByLimit(ctx, t)
	switch {
	case err != nil:
		return s.refuseUnlisted(ctx, t, " The next step of "+t.Key+" cannot be read.")
	case held:
		return s.refuseUnlisted(ctx, t, "")
	}
	return nil
}

// refuseUnlisted refuses new work while no session is listed; failed says what else is unknown.
func (s *Service) refuseUnlisted(ctx context.Context, t *taskmodel.Task, failed string) error {
	n, err := s.openPulls(ctx, t.ProjectID)
	have := fmt.Sprintf("the project has %d open pull requests", n)
	if err != nil {
		have = "the open pull requests of the project cannot be counted"
	}
	refusal := errx.Conflict(fmt.Sprintf("nothing was started: %s, the limit is 0 (two for each session listed for tasks, and none is listed), so no task to start goes out.%s %s waits until the owner lists a session in the orchestrator settings.", have, failed, t.Key))
	if err != nil {
		return refusal.Wrap(err)
	}
	return refusal
}
