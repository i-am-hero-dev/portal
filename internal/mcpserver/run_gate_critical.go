package mcpserver

import (
	"context"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// criticalFirst refuses an orchestrator run that hands out or has reviewed a task below
// critical while a step of a critical task has nobody. Any other caller is not limited.
// It is the last step before the write, as priority and steps change. settleFirst asks earlier.
func (s *Server) criticalFirst(ctx context.Context, t *taskmodel.Task) error {
	step, err := s.openCritical(ctx, t)
	if err != nil || step == nil {
		return err
	}
	return s.criticalRefusal(ctx, t, step)
}

// settleFirst is criticalFirst right after a request is found valid, for a critical text to
// settle only: a limit, a busy executor or red tests would hide what has to be done first.
func (s *Server) settleFirst(ctx context.Context, t *taskmodel.Task) error {
	step, err := s.openCritical(ctx, t)
	if err != nil || step == nil || step.Step != orchestrator.CriticalSettle {
		return err
	}
	return s.criticalRefusal(ctx, t, step)
}

// openCritical is the step that holds t back from this caller, nil when none does.
func (s *Server) openCritical(ctx context.Context, t *taskmodel.Task) (*orchestrator.CriticalStep, error) {
	if s.orchestrators == nil || !isOrchestrator(ctx) {
		return nil, nil //nolint:nilnil // not limited
	}
	now, err := s.cfg.Tasks.GetByID(ctx, t.ID.Hex())
	if err != nil || now.Priority == taskmodel.PriorityCritical {
		return nil, err
	}
	return s.orchestrators.CriticalStep(ctx, t.ProjectID)
}

func (s *Server) criticalRefusal(ctx context.Context, t *taskmodel.Task, step *orchestrator.CriticalStep) error {
	msg := "nothing was started: " + t.Key + " is not critical, and of the critical task " + step.TaskKey + " " + step.Step +
		". Do that step first: " + t.Key + " goes on once every step of every critical task has somebody."
	if step.Step != orchestrator.CriticalSettle {
		return errx.Conflict(msg)
	}
	listed, err := s.orchestrators.TaskSessions(ctx, t.ProjectID)
	if err != nil {
		return err
	}
	if len(listed) == 0 { // assign_task has nobody to give it to
		msg += " No session is listed for tasks, so assign_task cannot do it yet: the owner has to list one in the orchestrator settings of this project."
	}
	return errx.Conflict(msg)
}

// reserveReview is the one write of a review in progress, under the critical rule.
func (s *Server) reserveReview(ctx context.Context, t *taskmodel.Task, in *task.ReviewStartInput) (*taskmodel.ReviewHold, error) {
	if err := s.criticalFirst(ctx, t); err != nil {
		return nil, err
	}
	return s.cfg.Handoffs.StartReview(ctx, t.ID.Hex(), in)
}
