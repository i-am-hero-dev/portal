package automerge

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

const (
	// ciLease is how long one look or cleanup may keep the label for itself. One that
	// died blocks the others no longer than this.
	ciLease = time.Minute
	// ciLeaseWork ends the work of a holder well before others may take over.
	ciLeaseWork = 45 * time.Second
)

// withLabel runs do while nobody else changes the label of the checks on the pull
// request, on any server: the lease is in the task's record, whose save refuses a stale
// writer. held is false, and do did not run, while another has it.
func (a *Activity) withLabel(ctx context.Context, t *taskmodel.Task, repo string, pr int, do func(ctx context.Context, lease bson.ObjectID) error) (held bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, ciLeaseWork)
	defer cancel()
	lease, now := bson.NewObjectID(), a.now()
	_, held, err = delivery.Change(ctx, a.Records, recordOf(t), func(rec *model.Delivery) bool {
		return rec.LockCI(repo, pr, lease, now, now.Add(ciLease)) == nil
	})
	if err != nil || !held {
		return false, err
	}
	defer func() {
		_, _, uerr := delivery.Change(context.WithoutCancel(ctx), a.Records, recordOf(t), func(rec *model.Delivery) bool {
			return rec.UnlockCI(repo, pr, lease) == nil
		})
		if uerr != nil { // it ends by itself
			logctx.L(ctx, a.Log).Warn("automerge: the lease of the label is not given back", zap.String("task", t.Key), zap.Int("pr", pr), zap.Error(uerr))
		}
	}()
	return true, do(ctx, lease)
}

// DropCILabel takes the label off an open pull request that got a new commit. One that
// was put on for the commit GitHub shows now stays: the event of a push can come after
// the ok on it. An error is worth another try. ctx carries the tenant.
func (a *Activity) DropCILabel(ctx context.Context, taskID bson.ObjectID, repoName string, number int) error {
	ctx = systemCtx(ctx, tenant.Get(ctx))
	t, err := a.Tasks.Get(ctx, taskID)
	if err != nil {
		return fmt.Errorf("load task: %w", err)
	}
	if on, serr := a.Settings.Enabled(ctx, t.ProjectID); serr != nil || !on {
		return serr
	}
	repo, err := a.GitHub.Open(ctx, tenant.Get(ctx), t.ProjectID, repoName)
	if errors.Is(err, ErrNoAccess) { // stays so until a person connects the repo again
		logctx.L(ctx, a.Log).Warn("automerge: the label of the checks stays on", zap.String("task", t.Key), zap.Int("pr", number), zap.Error(err))
		return nil
	}
	if err != nil {
		return fmt.Errorf("open repo: %w", err)
	}
	held, err := a.withLabel(ctx, t, repoName, number, func(ctx context.Context, _ bson.ObjectID) error {
		return a.dropLocked(ctx, repo, t, repoName, number)
	})
	switch {
	case errors.Is(err, ErrLabelRefused): // the next ok meets the same and says it on the task
		logctx.L(ctx, a.Log).Warn("automerge: the label of the checks stays on", zap.String("task", t.Key), zap.Int("pr", number), zap.Error(err))
		return nil
	case err != nil:
		return fmt.Errorf("take the label off PR #%d: %w", number, err)
	case !held:
		return fmt.Errorf("take the label off PR #%d: its checks are being started", number)
	}
	return nil
}

func (a *Activity) dropLocked(ctx context.Context, repo Repo, t *taskmodel.Task, repoName string, number int) error {
	pr, err := pullRequest(ctx, repo, number)
	if err != nil {
		return err
	}
	if !pr.Open || !pr.CI.ByLabel() || !pr.labelled() {
		return nil
	}
	rec, err := a.record(ctx, t)
	if err != nil {
		return err
	}
	if p := rec.FindPR(repoName, number); p != nil && p.HeadSHA != pr.HeadSHA {
		return errors.New("GitHub shows another last commit than the record")
	}
	if asked := rec.CIAskOf(repoName, number); asked != nil && asked.SHA == pr.HeadSHA {
		return nil
	}
	return repo.Unlabel(ctx, number, pr.CI.Label)
}
