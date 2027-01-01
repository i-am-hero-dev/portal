package apps

import (
	"context"
	"errors"
	"fmt"

	"iamhero.dev/internal/attachment"

	"go.mongodb.org/mongo-driver/v2/bson"
	"iamhero.dev/internal/delivery"
	deliverysvc "iamhero.dev/internal/delivery/service"

	"iamhero.dev/internal/gtd"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// gtdAvailability answers "may a run of this task start now" with the same
// engine as the next-actions view, so a deferred task, one waiting on
// another, or one in a paused context is never run. A task on hold for
// something else is not a next action, but whoever starts it may.
type gtdAvailability struct{ svc *gtd.Service }

func (g gtdAvailability) Available(ctx context.Context, t *taskmodel.Task) (bool, error) {
	snap, err := g.svc.Snapshot(ctx)
	if err != nil {
		return false, fmt.Errorf("gtd snapshot: %w", err)
	}
	return snap.Index.Startable(t), nil
}

// taskPRs reads the PRs of a task from its delivery record.
type taskPRs struct{ svc *deliverysvc.Service }

func (p taskPRs) PRBranches(ctx context.Context, taskID bson.ObjectID) ([]string, error) {
	rec, err := p.svc.Get(ctx, taskID)
	if errors.Is(err, delivery.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rec.PRs))
	for i := range rec.PRs {
		out = append(out, rec.PRs[i].Repo+" "+rec.PRs[i].Branch)
	}
	return out, nil
}

// runAttacher adapts the attachment service to the run service.
type runAttacher struct{ svc *attachment.Service }

func (a runAttacher) Add(ctx context.Context, taskID bson.ObjectID, name string, data []byte) (string, error) {
	// Replace, not Add: a later run's file of the same name (screenshots,
	// review.md) takes the place of the runner's earlier one.
	att, err := a.svc.Replace(ctx, taskID, name, data)
	if err != nil {
		return "", err
	}
	return att.Name, nil
}

// newStartedRuns finds the runs that scheduled messages started.
func newStartedRuns(ses *mg.Session) runnersvc.StartedRuns {
	return runnersvc.StartedRuns{Runs: runnerstore.NewRunStorage(ses)}
}
