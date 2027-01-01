package main

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/automerge"
	deliverystore "iamhero.dev/internal/delivery/storage"
	githubapp "iamhero.dev/internal/github"
	"iamhero.dev/internal/tierdiff"
	"iamhero.dev/pkg/mg"
)

// registerTierDiff registers the workflow that records a task's actual tier
// when it is handed over for review. It shares the GitHub App client, the task
// service and the tier service with auto-merge, so it is off with it.
func registerTierDiff(w worker.Worker, ses *mg.Session, app *githubapp.AppClient, tasks automerge.Tasks,
	runs automerge.Runs, tiers tierdiff.Tiers, log *zap.Logger,
) {
	tierdiff.Register(w, &tierdiff.Activity{
		GitHub:  githubapp.TierDiffAPI{App: app},
		Tasks:   tasks,
		Runs:    tierRuns{inner: runs},
		Records: deliverystore.New(ses),
		Tiers:   tiers,
		Log:     log.Named("tierdiff"),
	})
	log.Info("tier diff workflow registered")
}

// tierRuns adapts the auto-merge run reader (the same PRs, another type).
type tierRuns struct{ inner automerge.Runs }

var _ tierdiff.Runs = tierRuns{}

func (r tierRuns) PRs(ctx context.Context, taskID bson.ObjectID) ([]tierdiff.RunPR, error) {
	prs, err := r.inner.PRs(ctx, taskID)
	if err != nil {
		return nil, err
	}
	out := make([]tierdiff.RunPR, 0, len(prs))
	for _, p := range prs {
		out = append(out, tierdiff.RunPR{Repo: p.Repo, Number: p.Number})
	}
	return out, nil
}
