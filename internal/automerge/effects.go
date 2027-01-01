package automerge

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/logctx"
)

// maxReasonRunes bounds a reason taken from GitHub's own error text.
const maxReasonRunes = 300

const alreadyMerged = "already merged by auto-merge"

// settle acts on a decision that is not a merge. A merge that waits to be finished is
// finished first, whatever was decided. Silent actions (ignore, wait) do nothing. A block
// or a failure is recorded and commented once per (PR, head sha, reason): the next check
// run of the same head, which reaches the same verdict, adds nothing. While another look
// may be merging the head or tells the task about it, nothing is done or said, and the
// head is looked at again.
func (a *Activity) settle(ctx context.Context, in Input, t *taskmodel.Task, d Decision) (Result, error) {
	if d.Action == ActionFail && !d.Conflict && d.Fix == "" {
		d.Reason, d.Fix = "ci red: "+d.Reason, "fix the check on the PR branch"+d.said
	}
	res := Result{Action: d.Action, Reason: d.Reason}
	rec, err := a.record(ctx, t) // as it is now, before the task is moved
	if err != nil {
		return Result{}, err
	}
	in = atFinish(rec, in)
	if e := rec.FindAutoMerge(in.Repo, in.PR, in.SHA); e != nil && e.Outcome == model.AutoMergeMerged {
		return res, nil
	}
	if f := rec.FindFinish(in.Repo, in.PR, in.SHA); f != nil {
		return a.finishMerged(ctx, in, t, "", f.Checks) // it is merged, whatever this look could read
	}
	if d.Action == ActionIgnore {
		return res, nil
	}
	if rec.Busy(in.Repo, in.PR, in.SHA, a.now()) {
		return Result{Action: ActionWait, Reason: mergeWait}, nil
	}
	rec, wait, err := a.tellLeft(ctx, in, t, rec, &d)
	if err != nil {
		return Result{}, err
	}
	if wait {
		return Result{Action: ActionWait, Reason: mergeWait}, nil
	}
	if d.Action == ActionWait && (strings.HasPrefix(d.Reason, tasktier.WaitPrefix) || strings.HasPrefix(d.Reason, tasktier.FileWaitPrefix) || d.Reason == codexWait) {
		told, werr := a.sayWaiting(ctx, in, t, d)
		return unlessBusy(res, told), werr
	}
	if d.Action != ActionBlock && d.Action != ActionFail {
		return res, nil
	}
	outcome, fix := model.AutoMergeNotMerged, d.Fix
	switch {
	case d.Conflict:
		outcome, fix = model.AutoMergeConflict, "bring the PR branch up to date with its base branch and push it"
	case d.Action == ActionFail:
		outcome = model.AutoMergeCheckFailed
	}
	moved, off := false, false
	entry := model.AutoMerge{Repo: in.Repo, Number: in.PR, SHA: in.SHA, Outcome: outcome, Reason: d.Reason, Fix: fix, Blocker: d.Blocker, At: a.now()}
	if t, off, err = a.overtaken(ctx, in, t, rec, &entry, &d); err != nil {
		return Result{}, err
	}
	if off {
		return a.dropLeft(ctx, in, t)
	}
	told, err := a.sayWhen(ctx, t, &entry, func(rec *model.Delivery) error {
		if off = notNow(rec, in, &d); off { // in the write itself: a hold may have come since
			return errOvertaken
		}
		return rec.Settle(&entry)
	}, a.sayer(&entry), func() (string, error) {
		var aerr error
		if d.Action == ActionFail && t.WorkStatus() == taskmodel.StatusReview {
			moved, aerr = a.sendBack(ctx, in, t, &entry, &d) // after an error the next try finds the task where it is and moves it
		} else {
			aerr = a.mustStand(ctx, in, t, &d)
		}
		if aerr == nil {
			aerr = a.endReviews(ctx, in, t, &d, moved)
		}
		return notMergedBody(&entry, moved || d.finishing), aerr
	})
	if off || errors.Is(err, errOvertaken) {
		return a.dropLeft(ctx, in, t)
	}
	if err != nil {
		return Result{}, err
	}
	if !told {
		return unlessBusy(res, false), nil
	}
	logctx.L(ctx, a.Log).Info("automerge: not merged", zap.String("task", t.Key), zap.Int("pr", in.PR), zap.String("reason", d.Reason), zap.Bool("movedBack", moved))
	return res, nil
}

// sayer writes the comment of a verdict in its type.
func (a *Activity) sayer(e *model.AutoMerge) say {
	if e.Blocker {
		return a.Tasks.Blocker
	}
	return a.Tasks.Comment
}

func notMergedBody(e *model.AutoMerge, moved bool) string {
	body := fmt.Sprintf("PR #%d not merged: %s", e.Number, e.Reason)
	if moved {
		body += ". The task is back in progress: " + e.Fix + "."
	}
	return body
}

// unlessBusy is res, or the wait for the look that was faster.
func unlessBusy(res Result, told bool) Result {
	if !told {
		return Result{Action: ActionWait, Reason: mergeWait}
	}
	return res
}

// sayWaiting comments once that the PR waits (for another PR of the task, for the
// tier file or for an ok of Codex) and records it as waiting, so the PR is judged again when that
// is over. A quiet wait is only recorded.
func (a *Activity) sayWaiting(ctx context.Context, in Input, t *taskmodel.Task, d Decision) (bool, error) {
	entry := model.AutoMerge{Repo: in.Repo, Number: in.PR, SHA: in.SHA, Outcome: model.AutoMergeWaiting, Reason: d.Reason, At: a.now()}
	if d.Quiet {
		return a.saveEntry(ctx, t, &entry)
	}
	return a.sayOnce(ctx, t, &entry, func() (string, error) {
		return fmt.Sprintf("PR #%d not merged yet: %s", in.PR, d.Reason), nil
	})
}

// recordOf names the record of t; it is a new one when the task has none.
func recordOf(t *taskmodel.Task) *model.Delivery {
	return &model.Delivery{TaskID: t.ID, TaskKey: t.Key, ProjectID: t.ProjectID}
}

// merge writes the "merging" record, calls GitHub's squash merge and
// finishes. A refusal has the head judged again at once, and is a verdict (recorded as
// not merged) only at the last look; any other error
// is returned so Temporal retries, and the retry finds the record.
func (a *Activity) merge(ctx context.Context, repo Repo, in Input, t *taskmodel.Task, rec *model.Delivery, judged *PRState, d Decision) (Result, error) {
	if e := rec.FindAutoMerge(in.Repo, in.PR, in.SHA); e != nil && e.Outcome == model.AutoMergeMerged {
		return Result{Action: ActionIgnore, Reason: alreadyMerged}, nil
	}
	commits, err := repo.Commits(ctx, in.PR)
	if err != nil {
		return Result{}, unreadable("read commits", err)
	}
	merging := model.AutoMerge{Repo: in.Repo, Number: in.PR, SHA: in.SHA, Outcome: model.AutoMergeMerging, Checks: d.Passed, At: a.now(), Attempt: bson.NewObjectID()}
	held, err := a.startMerging(ctx, t, &merging)
	if err != nil {
		return Result{}, err
	}
	if held != nil {
		return a.settle(ctx, in, t, *held)
	}
	if moved, merr := a.prMoved(ctx, repo, t, &merging, judged); merr != nil {
		return Result{}, merr
	} else if moved {
		return Result{Action: ActionWait, Reason: movedWait}, nil
	}
	if moved, merr := a.reviewsMoved(ctx, t, &merging, d.reviews); merr != nil {
		return Result{}, merr
	} else if moved {
		return Result{Action: ActionWait, Reason: verdictWait}, nil
	}
	if moved, merr := a.scenariosMoved(ctx, t, &merging, d.proof); merr != nil {
		return Result{}, merr
	} else if moved {
		return Result{Action: ActionWait, Reason: scenariosWait}, nil
	}
	merged, err := repo.Merge(ctx, in.PR, in.SHA, squashMessage(t, in.PR, commits))
	if errors.Is(err, ErrMergeRefused) {
		// Only this attempt is over: another may be on its way, settle looks.
		if terr := a.takeBack(context.WithoutCancel(ctx), t, &merging); terr != nil {
			return Result{}, terr
		}
		if !in.LastMerge { // it was clean a moment ago: main moved on, or GitHub computes again
			logctx.L(ctx, a.Log).Info("automerge: the merge was refused, it is judged again", zap.String("task", t.Key), zap.Int("pr", in.PR), zap.Error(err))
			return Result{Action: ActionWait, Reason: refusedWait}, nil
		}
		return a.settle(ctx, in, t, Decision{Action: ActionBlock, Reason: truncate(err.Error())})
	}
	if err != nil {
		return Result{}, fmt.Errorf("merge PR #%d: %w", in.PR, err)
	}
	return a.finishMerged(ctx, in, t, merged, d.Passed)
}

// truncate cuts a reason to maxReasonRunes.
func truncate(s string) string {
	if r := []rune(s); len(r) > maxReasonRunes {
		return string(r[:maxReasonRunes]) + "..."
	}
	return s
}
