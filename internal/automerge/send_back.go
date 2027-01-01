package automerge

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// movedWait: the pull request changed while a look was at it, so what the look found is
// about something else. It is judged anew at once.
const movedWait = "the pull request changed during the look"

// stillFails reads the pull request and its checks once more right before a task is taken
// out of review for them. The first read may be a minute old: a push, a newer run of the
// check or a close since then would send back work that is all right. d comes back when
// nothing of that happened.
func stillFails(ctx context.Context, repo Repo, in Input, t *taskmodel.Task, seen *PRState, checks []Check, d Decision) (Decision, error) {
	if d.Action != ActionFail || t.WorkStatus() != taskmodel.StatusReview {
		return d, nil
	}
	moved := Decision{Action: ActionWait, Reason: movedWait}
	pr, err := repo.PullRequest(ctx, in.PR)
	if err != nil {
		return d, unreadable("read PR before the task goes back", err)
	}
	if !pr.Open || pr.Merged || pr.HeadSHA != seen.HeadSHA || pr.BaseRef != seen.BaseRef || pr.MergeableState != seen.MergeableState && (d.Conflict || pr.MergeableState == "dirty" || pr.computing()) {
		return moved, nil
	}
	if d.Conflict {
		return d, nil
	}
	now, _, err := repo.CheckRuns(ctx, in.SHA)
	if err != nil {
		return d, unreadable("read the checks before the task goes back", err)
	}
	was, is := named(checks, d.Check), named(now, d.Check)
	if len(was) != len(is) || slices.ContainsFunc(was, func(c Check) bool { return !slices.Contains(is, c) }) { //nolint:gocritic // a few small rows
		return moved, nil // a newer run, or the same one goes on
	}
	return d, nil
}

// named are the runs of the check of this name.
func named(checks []Check, name string) []Check {
	return slices.DeleteFunc(slices.Clone(checks), func(c Check) bool { return c.Name != name }) //nolint:gocritic // at most MaxChecks small rows
}

// overtakenWait: a review, a hold or the task changed, so the verdict is not said.
const overtakenWait = "a review, a hold or the task changed during the look"

var errOvertaken = errors.New(overtakenWait)

// conditional: d counts only while what the look was started or judged by stands, see
// stands. What a try before this one did is told whatever changed since.
func conditional(in Input, d *Decision) bool {
	return !d.finishing && (d.needsOK || in.Swept && d.Action == ActionFail)
}

// overtaken: d does not stand any more, before it is written as entry. It returns the task
// as it is now.
func (a *Activity) overtaken(ctx context.Context, in Input, t *taskmodel.Task, rec *model.Delivery, entry *model.AutoMerge, d *Decision) (*taskmodel.Task, bool, error) {
	left := rec.FindAutoMerge(in.Repo, in.PR, in.SHA)
	untold := left != nil && left.LeftUntold(a.now()) && sayKey(left) == sayKey(entry)
	if d.Action == ActionFail && (untold || conditional(in, d)) {
		now, err := a.Tasks.Get(ctx, t.ID)
		if err != nil {
			return nil, false, fmt.Errorf("load the task before it goes back: %w", err)
		}
		// A try before this one may have moved the task and not told it. That is said still.
		t, d.finishing = now, untold && movedFor(now, left)
		if untold && d.said == "" && left.Fix != "" {
			entry.Fix = left.Fix // with what the run said when it could be read
		}
	}
	if !conditional(in, d) {
		return t, false, nil
	}
	ok, err := a.stands(ctx, in, t, d)
	return t, !ok, err
}

// sendBack takes the task out of review for d, and the move names its verdict e. One with a
// condition is checked in the move, on each try of it, and errOvertaken says that it does not
// stand any more or that somebody moved the task.
func (a *Activity) sendBack(ctx context.Context, in Input, t *taskmodel.Task, e *model.AutoMerge, d *Decision) (bool, error) {
	still := func(ctx context.Context) (bool, error) { return a.stands(ctx, in, t, d) }
	conflict, err := a.unapprovedConflict(ctx, in, t, d)
	if err != nil {
		return false, err
	}
	var moved bool
	// A conflict the owner was asked to merge is a back with or without an ok: the question
	// must not hold the task again.
	if conflict || d.Conflict && t.NamedForMerge(in.Repo, in.PR) {
		moved, err = a.Tasks.MoveForConflict(ctx, t, sayKey(e), still)
	} else {
		moved, err = a.Tasks.MoveFor(ctx, t, taskmodel.StatusInProgress, sayKey(e), still)
	}
	if err == nil && !moved && conditional(in, d) {
		return false, errOvertaken
	}
	return a.unlessRefused(ctx, t, taskmodel.StatusInProgress, moved, err)
}

// mustStand is errOvertaken when d does not stand any more.
func (a *Activity) mustStand(ctx context.Context, in Input, t *taskmodel.Task, d *Decision) error {
	if ok, err := a.stands(ctx, in, t, d); err != nil || ok {
		return err
	}
	return errOvertaken
}

// stands reads everything that d depends on anew. A look of the sweep takes a task out of
// review only while the task is there and not on hold and its pull request has an ok; a
// look for a conflict alone asks for no ok.
func (a *Activity) stands(ctx context.Context, in Input, t *taskmodel.Task, d *Decision) (bool, error) {
	if !conditional(in, d) {
		return true, nil
	}
	rec, err := a.record(ctx, t)
	if err != nil || notNow(rec, in, d) {
		return false, err
	}
	if d.needsOK {
		if now, verr := a.Reviews.Version(ctx, t.ID); verr != nil || now != d.reviews {
			return false, wrapReviews(verr)
		}
	}
	if !in.Swept || d.Action != ActionFail {
		return true, nil
	}
	now, err := a.Tasks.Get(ctx, t.ID)
	if err != nil {
		return false, fmt.Errorf("load the task before it goes back: %w", err)
	}
	if now.Status != taskmodel.StatusReview && (!d.Conflict || !now.AwaitsMergeOf(in.Repo, in.PR)) {
		return false, nil
	}
	if in.ConflictOnly { // a conflict needs no ok, and one with an ok goes its usual way
		taken, terr := a.takenElsewhere(ctx, in, now)
		return !taken, terr
	}
	if a.Reviews == nil {
		return false, nil
	}
	ok, err := a.Reviews.Approved(ctx, now, in.Repo, in.SHA)
	return ok, wrapReviews(err)
}

func wrapReviews(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("read the reviews before the task is told: %w", err)
}

// notNow: the record says that d may not be written or told.
func notNow(rec *model.Delivery, in Input, d *Decision) bool {
	if !conditional(in, d) {
		return false
	}
	swept, p := in.Swept && d.Action == ActionFail, rec.FindPR(in.Repo, in.PR)
	if p == nil {
		return swept
	}
	// That the checks did not start is said also under a hold, which stops only the merge.
	stuck := d.needsOK && d.Blocker
	return swept && (p.Hold() != nil && !stuck || p.State != model.PROpen || p.HeadSHA != in.SHA)
}
