package automerge

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/taskkey"
)

// ours: the merge of this head is one that auto-merge sent and nobody finished yet. checks
// is how many had passed.
func ours(rec *model.Delivery, in Input) (checks int, yes bool) {
	return rec.OurMerge(in.Repo, in.PR, in.SHA)
}

// atFinish: a merge of the pull request that waits to be finished says which head was
// merged, and stops every verdict on the others. A look at another head goes on at that
// one: the look that began to finish it may have died, and no other may come.
func atFinish(rec *model.Delivery, in Input) Input {
	if f := rec.FinishOf(in.Repo, in.PR); f != nil {
		in.SHA = f.SHA
	}
	return in
}

// noCommit: our merge of the head is finished, and nobody told its commit yet.
func noCommit(rec *model.Delivery, in Input) bool {
	e, pr := rec.FindAutoMerge(in.Repo, in.PR, in.SHA), rec.FindPR(in.Repo, in.PR)
	return e != nil && e.Outcome == model.AutoMergeMerged && pr != nil && pr.State == model.PRMerged && pr.MergeSHA == ""
}

// keepMerged stores that our merge of the head went through, with its commit, for the look
// that finishes it: this one has to wait, and GitHub may not be readable then. One that was
// finished without its commit since the record was read only gets the commit.
func (a *Activity) keepMerged(ctx context.Context, in Input, t *taskmodel.Task, merged string) error {
	_, _, err := delivery.Change(ctx, a.Records, recordOf(t), func(rec *model.Delivery) bool {
		return rec.KeepMerge(&model.MergeFinish{Repo: in.Repo, Number: in.PR, SHA: in.SHA, MergeSHA: merged}) == nil
	})
	return err
}

// finishMerged records the merge, with its commit when GitHub named it, moves the task to
// review, where Merged finds it, unless another pull request of it needs work
// (comesBack), and tells it. The "merged" event may have come first
// or may never come. The verdict is recorded last: a try that ends before finds the
// merge in Finishes and does the rest. There it also holds the pull request from
// the first write to the last. While another look finishes it, or tells the task that nobody knows
// whether it is merged or another verdict on the head, it waits: the comment of that look
// may still fail, and then the next look says that it is merged. Once the merge is
// recorded, nobody can begin to tell that nobody knows.
func (a *Activity) finishMerged(ctx context.Context, in Input, t *taskmodel.Task, merged string, passed int) (Result, error) {
	by := bson.NewObjectID()
	finish := model.MergeFinish{Repo: in.Repo, Number: in.PR, SHA: in.SHA, Checks: passed, MergeSHA: merged, By: by}
	pr := model.PR{Title: t.Title, URL: fmt.Sprintf("https://github.com/%s/pull/%d", in.Repo, in.PR), Branch: taskkey.Branch(t.Key)}
	var refused error // of the last run of the function
	rec, _, err := delivery.Change(ctx, a.Records, recordOf(t), func(rec *model.Delivery) bool {
		if refused = rec.BeginFinish(&finish, &pr, a.now()); refused == nil {
			return true
		}
		return rec.MergeSeen(&finish) // what this look knows of it is for the one that finishes it
	})
	// Also after an error: the write may be stored and only the answer lost. It finds
	// nothing once "merged" is written.
	defer a.leaveFinish(context.WithoutCancel(ctx), in, t, by)
	if err != nil {
		return Result{}, err
	}
	if errors.Is(refused, model.ErrMerged) {
		return Result{Action: ActionMerge}, nil
	}
	if refused != nil {
		return Result{Action: ActionWait, Reason: mergeWait}, nil
	}
	if comesBack(t, rec, in) {
		if err = a.handOverMerged(ctx, t); err != nil {
			return Result{}, err
		}
	}
	entry := model.AutoMerge{Repo: in.Repo, Number: in.PR, SHA: in.SHA, Outcome: model.AutoMergeMerged, Checks: passed, At: a.now()}
	if err = a.comment(ctx, t, sayKey(&entry), fmt.Sprintf("auto-merged PR #%d after %d checks passed", in.PR, passed)); err != nil {
		return Result{}, err
	}
	_, _, err = delivery.Change(ctx, a.Records, recordOf(t), func(rec *model.Delivery) bool {
		if refused = rec.TellMerged(&entry, by); refused != nil {
			return false
		}
		rec.UpdatedAt = a.now()
		return true
	})
	if err != nil {
		return Result{}, err
	}
	if errors.Is(refused, model.ErrOvertaken) { // the next look does the rest
		return Result{Action: ActionWait, Reason: mergeWait}, nil
	}
	logctx.L(ctx, a.Log).Info("automerge: merged", zap.String("task", t.Key), zap.Int("pr", in.PR), zap.Int("checks", passed))
	return Result{Action: ActionMerge}, nil
}

// leaveFinish lets the merge go when this look did not finish it. A failure is only
// logged: the next look then waits until the hold is too old.
func (a *Activity) leaveFinish(ctx context.Context, in Input, t *taskmodel.Task, by bson.ObjectID) {
	if _, _, err := delivery.Change(ctx, a.Records, recordOf(t), func(rec *model.Delivery) bool { return rec.LeaveFinish(by) == nil }); err != nil {
		logctx.L(ctx, a.Log).Warn("automerge: let the merge go", zap.String("task", t.Key), zap.Int("pr", in.PR), zap.Error(err))
	}
}
