package remerge

import (
	"cmp"
	"context"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// Wanted is what Waiter needs of the Store.
type Wanted interface {
	Want(ctx context.Context, j *Job) (*Job, error)
	Get(ctx context.Context, tenantID string, id bson.ObjectID) (*Job, error)
}

var _ Wanted = (*Store)(nil)

// Waiter asks the machines of a task's owner for a patch and waits for it.
type Waiter struct {
	Jobs  Wanted
	Every time.Duration
}

// Of returns the outcome of the commit's job and its patch. It waits as long as ctx
// lives; without an answer the outcome is proto.ResolutionUnavailable.
func (w *Waiter) Of(ctx context.Context, t *taskmodel.Task, ownerID, repo, sha string) (outcome, patch string) {
	j, err := w.wait(ctx, t, ownerID, repo, sha)
	if err != nil {
		logctx.L(ctx, zap.L()).Warn("no patch of the resolved conflicts", zap.String("repo", repo), zap.String("sha", sha), zap.Error(err))
		return proto.ResolutionUnavailable, ""
	}
	return j.Outcome, j.Patch
}

func (w *Waiter) wait(ctx context.Context, t *taskmodel.Task, ownerID, repo, sha string) (*Job, error) {
	if !gitsha.Full(sha) {
		return nil, ErrNoJob
	}
	j, err := w.Jobs.Want(ctx, &Job{TenantID: t.TenantID, OwnerID: cmp.Or(ownerID, t.TenantID), TaskID: t.ID, Repo: strings.ToLower(repo), SHA: sha, CreatedAt: utc.Now()})
	if err != nil {
		return nil, err
	}
	again := time.NewTicker(w.Every)
	defer again.Stop()
	for j.State != Done {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-again.C:
		}
		if j, err = w.Jobs.Get(ctx, t.TenantID, j.ID); err != nil {
			return nil, err
		}
	}
	return j, nil
}
