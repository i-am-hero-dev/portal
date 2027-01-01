package automerge

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// criticalLabel says on GitHub that the task is critical: a workflow can have a runner of its
// own for such checks (docs/dev.md). It starts nothing, and GitHub makes it where it is missing.
const criticalLabel = "critical"

// markCritical has the pull request carry the label while its task is critical, and only then.
// It comes before the label of the checks: GitHub chooses the runner by the labels that are on
// when that one comes. The priority is read again: it can have changed since the look began.
func (a *Activity) markCritical(ctx context.Context, repo Repo, number int, id bson.ObjectID, pr *PRState, ciLabel string) error {
	if strings.EqualFold(ciLabel, criticalLabel) {
		return nil // here it is the label that starts the checks
	}
	t, err := a.Tasks.Get(ctx, id)
	if err != nil {
		return fmt.Errorf("read the priority of the task: %w", err)
	}
	critical := t.Priority == taskmodel.PriorityCritical
	has := slices.ContainsFunc(pr.Labels, func(l string) bool { return strings.EqualFold(l, criticalLabel) })
	if critical == has {
		return nil
	}
	change, how := repo.Label, "put it on"
	if has {
		change, how = repo.Unlabel, "take it off"
	}
	if err = change(ctx, number, criticalLabel); err != nil {
		return fmt.Errorf("%w: the label %s: %s: %w", errLabelCall, criticalLabel, how, err)
	}
	return nil
}

// priorityChanged marks a head whose task got another priority after its checks were asked
// for. A build that is queued stays where it is, the next one goes by the new priority. A
// failure is only logged: the next look tries again.
func (a *Activity) priorityChanged(ctx context.Context, repo Repo, in Input, t *taskmodel.Task, f *Facts, pr *PRState) {
	if !pr.Open || pr.HeadSHA != in.SHA || !pr.CI.ByLabel() || !pr.labelled() && f.labelled.IsZero() {
		return
	}
	if err := a.markCritical(ctx, repo, in.PR, t.ID, pr, pr.CI.Label); err != nil {
		logctx.L(ctx, a.Log).Warn("automerge: the pull request does not show the priority of its task", zap.String("task", t.Key), zap.Int("pr", in.PR), zap.Error(err))
	}
}
