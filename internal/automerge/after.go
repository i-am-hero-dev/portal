package automerge

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/logctx"
)

// lookAtMerged asks for the look once the record has every PR of the task merged.
// GitHub's "merged" event does the same, but may never come.
func (a *Activity) lookAtMerged(ctx context.Context, in Input) error {
	taskID, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil || a.Merged == nil {
		return err
	}
	ctx = systemCtx(ctx, in.TenantID)
	rec, err := a.Records.Find(ctx, taskID)
	if errors.Is(err, delivery.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the delivery record: %w", err)
	}
	if _, all := rec.AllMerged(); !all {
		return nil
	}
	return a.Merged.Look(ctx, taskID)
}

// untie takes the commit that the pull request was merged as out of the tasks that only
// its message names (delivery.UntieSquash). A person may have merged the head with a
// message of their own while a merge of ours was on its way, and it counts as ours;
// GitHub's "merged" event does the same, but may never come. It goes by the record alone
// and comes after each look and each report, also one that failed or waits: the merge may
// be recorded all the same, by this one or before.
func (a *Activity) untie(ctx context.Context, in Input) error {
	taskID, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil || in.TenantID == "" {
		return err
	}
	ctx = systemCtx(ctx, in.TenantID)
	rec, err := a.Records.Find(ctx, taskID)
	if errors.Is(err, delivery.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the delivery record: %w", err)
	}
	pr := rec.FindPR(strings.ToLower(in.Repo), in.PR)
	if pr == nil || pr.State != model.PRMerged || pr.Base != "" {
		return nil
	}
	return delivery.UntieSquash(ctx, a.Records, rec.ProjectID, pr.Repo, pr.MergeSHA,
		func(ctx context.Context, of *model.Delivery, fn func(*model.Delivery) bool) error {
			_, _, cerr := delivery.Change(ctx, a.Records, of, func(d *model.Delivery) bool {
				if !fn(d) {
					return false
				}
				d.UpdatedAt = a.now()
				return true
			})
			return cerr
		})
}

// untieLater logs that untie failed after a look or a report that is tried again anyway:
// the workflow goes by the error of that one.
func (a *Activity) untieLater(ctx context.Context, in Input, err error) {
	if err != nil {
		logctx.L(ctx, a.Log).Warn("automerge: untie the merge from other tasks", zap.String("repo", in.Repo), zap.Int("pr", in.PR), zap.Error(err))
	}
}

// dropWaiting removes the waiting entry of an ignored PR so it is not woken
// again. Best effort, like waitingPRs.
func (a *Activity) dropWaiting(ctx context.Context, in Input) {
	taskID, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil {
		return
	}
	ctx = systemCtx(ctx, in.TenantID)
	repo := strings.ToLower(in.Repo)
	_, _, err = delivery.Change(ctx, a.Records, &model.Delivery{TaskID: taskID}, func(rec *model.Delivery) bool {
		return rec.DropWait(repo, in.PR, in.SHA, a.now()) == nil
	})
	if err != nil {
		logctx.L(ctx, a.Log).Warn("automerge: drop waiting entry", zap.Error(err))
	}
}

// waitingPRs finds the task's other PRs recorded as waiting for another PR.
// A failure to read is only logged: the next event for those PRs judges them
// anyway, this is the faster path.
func (a *Activity) waitingPRs(ctx context.Context, in Input) []Input {
	taskID, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil {
		return nil
	}
	ctx = systemCtx(ctx, in.TenantID)
	rec, err := a.Records.Find(ctx, taskID)
	if err != nil {
		if !errors.Is(err, delivery.ErrNotFound) {
			logctx.L(ctx, a.Log).Warn("automerge: read waiting PRs", zap.Error(err))
		}
		return nil
	}
	var out []Input
	for i := range rec.AutoMerges {
		e := &rec.AutoMerges[i]
		if e.Outcome != model.AutoMergeWaiting || (strings.EqualFold(e.Repo, in.Repo) && e.Number == in.PR) || len(out) == maxAgain {
			continue
		}
		out = append(out, Input{TenantID: in.TenantID, TaskID: in.TaskID, Repo: e.Repo, PR: e.Number, SHA: e.SHA})
	}
	return out
}

// maxAgain bounds how many waiting PRs one verdict wakes.
const maxAgain = 5
