package apps

import (
	"context"
	"errors"
	"fmt"

	"iamhero.dev/internal/attachment"

	"go.mongodb.org/mongo-driver/v2/bson"
	"iamhero.dev/internal/delivery"
	deliverysvc "iamhero.dev/internal/delivery/service"

	githubapp "iamhero.dev/internal/github"

	"iamhero.dev/internal/gtd"
	taskmodel "iamhero.dev/internal/task/model"
)

// gtdAvailability answers "is this task a next action now" with the same
// engine as the next-actions view, so a deferred task, one waiting on
// another, or one in a paused context is never run.
type gtdAvailability struct{ svc *gtd.Service }

func (g gtdAvailability) Available(ctx context.Context, t *taskmodel.Task) (bool, error) {
	snap, err := g.svc.Snapshot(ctx)
	if err != nil {
		return false, fmt.Errorf("gtd snapshot: %w", err)
	}
	return snap.Index.Available(t), nil
}

// appPRs adapts the App client to the run service (number + URL).
type appPRs struct{ *githubapp.AppClient }

func (a appPRs) OpenPR(ctx context.Context, token, owner, name, head, base, title, body string) (number int, url string, err error) {
	pr, err := a.AppClient.OpenPR(ctx, token, owner, name, head, base, title, body)
	if err != nil {
		return 0, "", err
	}
	return pr.Number, pr.URL, nil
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
