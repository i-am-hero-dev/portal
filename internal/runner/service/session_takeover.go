package service

import (
	"context"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/tags"
	taskmodel "iamhero.dev/internal/task/model"
)

// taskRuns is how many of a task's runs its page and its session pages look at.
const taskRuns = 5

// SessionTakeOver is what decides whether a session can be taken over: the
// same facts the runs line of the task page looks at.
type SessionTakeOver struct {
	// Runs are the task's last runs, newest first.
	Runs []*model.Run
	// Machines are the paired runners.
	Machines []*model.Runner
	// ForAgent: the task can be run. Check: its runs only read.
	ForAgent, Check bool
}

// takeOver reads the facts for a hosted Claude session; nil for a run that
// is never taken over from its session page.
func (s SessionReader) takeOver(ctx context.Context, run *model.Run, t *taskmodel.Task) (*SessionTakeOver, error) {
	if !run.CanHandOff() {
		return nil, nil
	}
	runs, err := s.Runs.ListByTask(ctx, run.TaskID, taskRuns)
	if err != nil {
		return nil, err
	}
	for i := range runs {
		runs[i] = runs[i].SeenBy(caller(ctx))
	}
	machines, err := s.Runners.FindActive(ctx)
	if err != nil {
		return nil, err
	}
	p, perr := tags.RunPipeline(t)
	return &SessionTakeOver{
		Runs: runs, Machines: machines, ForAgent: tags.IsAgentTask(t), Check: perr == nil && p == tags.ReadOnlyPipeline,
	}, nil
}
