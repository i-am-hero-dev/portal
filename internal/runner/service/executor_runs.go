package service

import (
	"context"
	"errors"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
)

// errNoAgentTag is ErrNotForAgent for an orchestrator, which cannot add the tag.
var errNoAgentTag = errx.Validation("this task has no agent tag, so no run can start on it: when a session is listed for tasks, give it the task with assign_task")

// ExecutorRuns queues the runs that work for an orchestrator.
type ExecutorRuns struct {
	Runs  *Runs
	Hosts Hosts
}

// StartExecutor queues a hosted Claude session for the task, under the rules of
// any agent run. The project's default decides whether it asks before it acts, as
// for every session a token starts.
func (s *ExecutorRuns) StartExecutor(ctx context.Context, in *runner.ExecutorStart) error {
	rn, err := s.Hosts.pick(ctx, in.Task.ProjectID, hostsSessions)
	if err != nil {
		return err
	}
	if err = s.Hosts.Logins.free(ctx, in.Task.ProjectID, rn); err != nil {
		return err
	}
	if err = s.Runs.needsYes(ctx, in.Task); err != nil {
		return err
	}
	_, err = s.Runs.queueIf(ctx, in.Task.ID.Hex(), model.ModeAuto, in.May, func(r *model.Run) {
		r.ID, r.Slot = in.ID, in.Slot
		r.PinnedRunnerID, r.Pipeline = &rn.ID, model.SessionPipeline
		r.DangerChoice = projectDanger(model.ModeAuto, model.SessionPipeline)
	})
	if errors.Is(err, ErrNotForAgent) {
		return errNoAgentTag
	}
	return err
}
