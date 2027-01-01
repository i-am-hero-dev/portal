package automerge

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Reviewing ends the reviews that read a head whose pull request cannot be merged as it is.
type Reviewing interface {
	EndReviews(ctx context.Context, taskID bson.ObjectID, repo, sha string) error
}

// conflictLook judges one thing of a head without the ok: whether it conflicts with its base.
// Nothing else of the gate runs, so nothing is started, merged or said for such a head. A
// head is sent back for it once.
func (a *Activity) conflictLook(ctx context.Context, in Input, t *taskmodel.Task) (Result, error) {
	ignore := Result{Action: ActionIgnore}
	rec, err := a.record(ctx, t)
	if err != nil {
		return Result{}, err
	}
	e := rec.FindAutoMerge(in.Repo, in.PR, in.SHA)
	conflict := e != nil && e.Outcome == model.AutoMergeConflict
	if conflict && movedFor(t, e) { // a try before this one moved it
		if e.LeftUntold(a.now()) {
			return a.settle(ctx, in, t, conflictDecision(e.Reason))
		}
		if !e.Telling.IsZero() { // it may have died: its hold ends by itself
			return Result{Action: ActionWait, Reason: mergeWait}, nil
		}
	}
	p := rec.FindPR(in.Repo, in.PR)
	if !conflictable(t, in) || conflict && sentBackFor(t, e) ||
		p == nil || p.State != model.PROpen || p.HeadSHA != in.SHA || p.Hold() != nil {
		return ignore, nil
	}
	if on, serr := a.Settings.Enabled(ctx, t.ProjectID); serr != nil || !on {
		return ignore, serr
	}
	repo, err := a.GitHub.Open(ctx, in.TenantID, t.ProjectID, in.Repo)
	if errors.Is(err, ErrNoAccess) {
		return ignore, nil
	}
	if err != nil {
		return Result{}, unreadable("open repo", err)
	}
	if taken, terr := a.takenElsewhere(ctx, in, t); terr != nil || taken {
		return ignore, terr
	}
	repo = metadataOnly{repo}
	pr, err := repo.PullRequest(ctx, in.PR)
	if err != nil {
		return Result{}, unreadable("read PR", err)
	}
	switch {
	case !pr.Open || pr.Merged || pr.HeadSHA != in.SHA || pr.DefaultBranch == "" || pr.BaseRef != pr.DefaultBranch:
		return ignore, nil
	case pr.computing():
		return Result{Action: ActionWait, Reason: mergeableWait}, nil
	case pr.MergeableState != "dirty":
		return ignore, nil
	}
	d, err := stillFails(ctx, repo, in, t, &pr, nil, conflictDecision("the PR conflicts with "+pr.BaseRef))
	if err != nil {
		return Result{}, err
	}
	return a.settle(ctx, in, t, d)
}

// conflictable: the task is in review, or on hold for the owner to merge this pull request.
func conflictable(t *taskmodel.Task, in Input) bool {
	return t.Status == taskmodel.StatusReview || t.AwaitsMergeOf(in.Repo, in.PR)
}

// takenElsewhere: the head has an ok, or a repair run has the task: the gate and the
// repair look after it, and a look for a conflict alone leaves it in review. Nobody looks
// after one that is held for the owner's merge.
func (a *Activity) takenElsewhere(ctx context.Context, in Input, t *taskmodel.Task) (bool, error) {
	if t.Repair.Busy() {
		return true, nil
	}
	if t.AwaitsMergeOf(in.Repo, in.PR) {
		return false, nil
	}
	if a.Reviews == nil {
		return false, nil
	}
	ok, err := a.Reviews.Approved(ctx, t, in.Repo, in.SHA)
	return ok, wrapReviews(err)
}

// unapprovedConflict: the send-back is for a conflict of a head without an ok, whichever
// look found it.
func (a *Activity) unapprovedConflict(ctx context.Context, in Input, t *taskmodel.Task, d *Decision) (bool, error) {
	if !d.Conflict || in.ConflictOnly || a.Reviews == nil {
		return d.Conflict, nil
	}
	ok, err := a.Reviews.Approved(ctx, t, in.Repo, in.SHA)
	return !ok, wrapReviews(err)
}

// metadataOnly reads a pull request without its files: a conflict needs none.
type metadataOnly struct{ Repo }

func (m metadataOnly) PullRequest(ctx context.Context, number int) (PRState, error) {
	return m.PullState(ctx, number)
}

// sentBackFor: the task was taken out of review for the verdict e before.
func sentBackFor(t *taskmodel.Task, e *model.AutoMerge) bool {
	key := sayKey(e)
	return slices.ContainsFunc(t.StatusHistory, func(c taskmodel.StatusChange) bool { return c.MovedFor == key })
}

func conflictDecision(reason string) Decision {
	return Decision{pull: true, Action: ActionFail, Conflict: true, Reason: reason}
}

// endReviews follows a move for a conflict, also the move of a try before this one.
func (a *Activity) endReviews(ctx context.Context, in Input, t *taskmodel.Task, d *Decision, moved bool) error {
	if !d.Conflict || !moved && !d.finishing || a.Reviewing == nil {
		return nil
	}
	if err := a.Reviewing.EndReviews(ctx, t.ID, in.Repo, in.SHA); err != nil {
		return fmt.Errorf("end the reviews of the conflicting head: %w", err)
	}
	return nil
}
