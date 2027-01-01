package automerge

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// mergeWait is why a look does nothing yet: another one may be merging the head,
// so whatever this look found is no verdict, or tells the task about it. The
// workflow looks again until every such look has ended or is too old.
const mergeWait = "another look at it has not ended"

// startMerging writes the "merging" entry, unless the pull request is on hold, is
// merged meanwhile or other looks are in the way: then it writes nothing and
// returns the decision that says so.
func (a *Activity) startMerging(ctx context.Context, t *taskmodel.Task, entry *model.AutoMerge) (held *Decision, err error) {
	_, _, err = delivery.Change(ctx, a.Records, recordOf(t), func(rec *model.Delivery) bool {
		held = nil // it runs again when somebody else saved the record
		switch refused := rec.StartMerging(entry); {
		case refused == nil:
			return true
		case errors.Is(refused, model.ErrOnHold):
			held = &Decision{Action: ActionBlock, Reason: truncate(model.HoldPrefix + rec.FindPR(entry.Repo, entry.Number).Hold().Reason)}
		case errors.Is(refused, model.ErrMerged):
			held = &Decision{Action: ActionIgnore, Reason: alreadyMerged}
		default:
			held = &Decision{Action: ActionWait, Reason: mergeWait}
		}
		return false
	})
	return held, err
}

// prMoved reads the pull request once more right before the merge, after the
// "merging" entry was written. GitHub refuses a merge at another head, but not into
// another branch, and the first read was before the checks, the reviews and the
// commits. When it is not the pull request that was judged any more, iamhero does not
// merge it by the rules of now, or it cannot be read, the entry is taken back and
// the pull request is judged again.
func (a *Activity) prMoved(ctx context.Context, repo Repo, t *taskmodel.Task, entry *model.AutoMerge, judged *PRState) (bool, error) {
	pr, err := pullRequest(ctx, repo, entry.Number)
	if err == nil && pr.HeadSHA == entry.SHA && pr.sameAs(judged) && pr.ownerMerges() == "" && pr.sessionMerges() == "" {
		return false, nil
	}
	if err != nil {
		err = unreadable("read PR once more", err)
	}
	if terr := a.takeBack(context.WithoutCancel(ctx), t, entry); terr != nil {
		return true, terr
	}
	if err == nil && pr.Merged && pr.HeadSHA == entry.SHA { // by another attempt, whose answer may be lost
		err = a.keepMerged(ctx, Input{Repo: entry.Repo, PR: entry.Number, SHA: entry.SHA}, t, pr.MergeSHA)
	}
	return true, err
}

// sameAs: the pull request still brings the change that was judged to the same place.
// The gate looked at the files of judged, so a list that is not whole now, or names
// other files, is another change also at the same head: the base moved, or GitHub did
// not send everything.
func (p *PRState) sameAs(judged *PRState) bool {
	return p.Open && !p.Merged && p.HeadSHA == judged.HeadSHA && p.HeadRef == judged.HeadRef &&
		p.BaseSHA == judged.BaseSHA && p.BaseRef == judged.BaseRef && p.DefaultBranch == judged.DefaultBranch &&
		p.BaseRepo == judged.BaseRepo && p.HeadRepo == judged.HeadRepo &&
		p.ChangedFiles == judged.ChangedFiles && !p.ListingIncomplete() && sameNames(p.Files, judged.Files)
}

func sameNames(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

// reviewsMoved is the last look before the merge call, after the "merging" entry
// was written: a verdict that was saved until then stops the merge, whatever this
// look was busy with when it came. The entry is taken back and the head is judged
// again; the reviews themselves are read there. A verdict that comes later finds
// the merge started.
func (a *Activity) reviewsMoved(ctx context.Context, t *taskmodel.Task, entry *model.AutoMerge, version string) (bool, error) {
	now, err := a.Reviews.Version(ctx, t.ID)
	if err == nil && now == version {
		return false, nil
	}
	if err != nil {
		err = fmt.Errorf("read the reviews once more: %w", err)
	}
	if terr := a.takeBack(context.WithoutCancel(ctx), t, entry); terr != nil {
		return true, terr
	}
	return true, err
}

// notMerged takes the merge calls out of the record that were over when the look began to
// read the pull request, for it found it not merged. It returns the record as it is then.
func (a *Activity) notMerged(ctx context.Context, in Input, t *taskmodel.Task, rec *model.Delivery, pr *PRState, began time.Time) (*model.Delivery, error) {
	if pr.Merged || !rec.NotMergedAt(in.Repo, in.PR, began) { // rec is a copy: what is stored is changed below
		return rec, nil
	}
	now, _, err := delivery.Change(ctx, a.Records, recordOf(t), func(rec *model.Delivery) bool { return rec.NotMergedAt(in.Repo, in.PR, began) })
	return now, err
}

// takeBack takes the entry of startMerging out of the record. The entries of
// other looks at the same head stay, whichever of them came first.
func (a *Activity) takeBack(ctx context.Context, t *taskmodel.Task, entry *model.AutoMerge) error {
	_, _, err := delivery.Change(ctx, a.Records, recordOf(t), func(rec *model.Delivery) bool { return rec.StopMerging(entry) == nil })
	return err
}
