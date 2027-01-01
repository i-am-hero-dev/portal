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
)

const (
	// rerunPutWait: this look asked for the second run, so the time to show up begins.
	rerunPutWait = "a check was cut off and was started once more just now"
	// rerunWait: the second run was asked for and is not seen.
	rerunWait = "a check was cut off, and its second run has not started yet"
	// rerunBusy: GitHub could not be asked. It runs a job again only when the whole run is
	// over, and no event tells iamhero of that.
	rerunBusy = "a check was cut off, and GitHub cannot start it again yet"
)

// rerun asks GitHub for the second run of a check that was cut off. The try is recorded
// first, by one look only, so there is no third run when the answer is lost. ctx, in and t
// are those of the look, d its verdict.
func (a *Activity) rerun(ctx context.Context, repo Repo, in Input, t *taskmodel.Task, d Decision) (Result, error) {
	wait := func(why string) (Result, error) { return Result{Action: ActionWait, Reason: why}, nil }
	try := *d.Rerun
	try.Repo, try.Number, try.SHA, try.Try, try.At = in.Repo, in.PR, in.SHA, bson.NewObjectID(), a.now()
	_, all, err := a.ofPR(ctx, t, in)
	if err != nil {
		return Result{}, err
	}
	at := keeperOf(all, &try) // one record per pull request, so one allowance
	_, took, err := delivery.Change(ctx, a.Records, at, func(rec *model.Delivery) bool { return rec.StartRerun(&try, d.seen) == nil })
	if err != nil {
		return Result{}, err
	}
	if !took {
		return wait(rerunWait)
	}
	stop, err := a.startAgain(ctx, repo, in, t, &try, d.reviews)
	if stop == nil && errors.Is(err, ErrRerunNotAsked) {
		logctx.L(ctx, a.Log).Warn("automerge: a check that was cut off cannot run again yet", zap.String("task", t.Key), zap.Int("pr", in.PR), zap.Error(err))
		why := truncate(err.Error())
		stop, err = &Decision{Action: ActionWait, Reason: rerunBusy}, nil
		if in.LastTry {
			stop = &Decision{Action: ActionBlock, Blocker: true, Reason: fmt.Sprintf("check %s %s, and iamhero could not start it again: %s. Log: %s. To go on, %s", try.Check, ended(&try), why, try.URL, byHand(try.Label))}
		}
	}
	if stop != nil {
		if derr := a.takeBackRerun(ctx, at, &try, d.seen); derr != nil {
			return Result{}, errors.Join(derr, err)
		}
		if err != nil {
			return Result{}, err // as it is: its type says that GitHub could not be read
		}
		return a.settle(ctx, in, t, *stop)
	}
	if errors.Is(err, ErrRerunRefused) {
		return a.settle(ctx, in, t, Decision{Action: ActionBlock, Blocker: true, Reason: fmt.Sprintf("check %s %s, and iamhero cannot start it again: %s. Log: %s. To go on, %s", try.Check, ended(&try), truncate(err.Error()), try.URL, byHand(try.Label))})
	}
	if err != nil { // GitHub may have done it: the next look finds the run, or asks once more
		logctx.L(ctx, a.Log).Warn("automerge: no answer to the second run of a check", zap.String("task", t.Key), zap.Int("pr", in.PR), zap.Error(err))
		return wait(rerunPutWait)
	}
	if _, _, err = delivery.Change(ctx, a.Records, at, func(rec *model.Delivery) bool { return rec.RerunAsked(&try) == nil }); err != nil {
		return Result{}, err
	}
	logctx.L(ctx, a.Log).Info("automerge: a check without a result runs again", zap.String("task", t.Key), zap.Int("pr", in.PR), zap.String("check", try.Check), zap.Int64("job", try.Job), zap.String("step", try.Step))
	if err = a.sayRerun(ctx, t, &try); err != nil {
		return Result{}, err
	}
	return wait(rerunPutWait)
}

// startAgain asks GitHub for the second run, unless something changed since the look: the
// run is only of use for a head that may be merged. After a stop, also one that comes with
// an error, GitHub was not asked. Other errors are those of Repo.RerunJob.
func (a *Activity) startAgain(ctx context.Context, repo Repo, in Input, t *taskmodel.Task, try *model.Rerun, reviews string) (*Decision, error) {
	if try.Label != "" {
		return a.newRun(ctx, repo, in, t, try, reviews)
	}
	stop, err := a.changedBefore(ctx, repo, in, t, try, reviews)
	if err != nil {
		return &Decision{}, err
	}
	if stop != nil {
		return stop, nil
	}
	return nil, repo.RerunJob(ctx, try.Job)
}

// changedBefore says what keeps the second run back since the look began, nil = nothing.
func (a *Activity) changedBefore(ctx context.Context, repo Repo, in Input, t *taskmodel.Task, try *model.Rerun, reviews string) (*Decision, error) {
	pr, err := repo.PullRequest(ctx, in.PR)
	if err != nil {
		return nil, unreadable("read PR before a check runs again", err)
	}
	switch {
	case !pr.Open, pr.HeadSHA != in.SHA, pr.MergeableState == "dirty":
		return &Decision{Action: ActionWait, Reason: ciLookWait}, nil
	case try.Label != "" && pr.computing(): // on a conflict GitHub starts nothing
		return &Decision{Action: ActionWait, Reason: mergeableWait}, nil
	}
	now, err := a.Reviews.Version(ctx, t.ID)
	if err != nil {
		return nil, fmt.Errorf("read the version of the reviews: %w", err)
	}
	if now != reviews {
		return &Decision{Action: ActionWait, Reason: verdictWait}, nil
	}
	return nil, nil
}

func (a *Activity) takeBackRerun(ctx context.Context, at *model.Delivery, try, before *model.Rerun) error {
	_, _, err := delivery.Change(context.WithoutCancel(ctx), a.Records, at, func(rec *model.Delivery) bool { return rec.DropRerun(try, before) == nil })
	return err
}

// sayReruns says each second run on the head that is not said yet: the look that asked for
// it may have ended before.
func (a *Activity) sayReruns(ctx context.Context, t *taskmodel.Task, f *Facts, checks []Check) error {
	for i := range f.Reran {
		if r := &f.Reran[i]; r.Asked || secondRun(r, checks) || f.runs.started(r) {
			if err := a.sayRerun(ctx, t, r); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *Activity) sayRerun(ctx context.Context, t *taskmodel.Task, r *model.Rerun) error {
	key := sayKey(&model.AutoMerge{Repo: r.Repo, Number: r.Number, SHA: r.SHA, Outcome: "rerun", Reason: fmt.Sprintf("%s|%d", r.Check, r.Suite)})
	how := "was cut off before it had a result: " + r.Why
	if r.Step != "" {
		how = ended(r)
	}
	return a.comment(ctx, t, key, fmt.Sprintf("PR #%d: check %s %s. No test failed, so the task is not sent back, and the check runs once more. Log: %s", r.Number, r.Check, how, r.URL))
}
