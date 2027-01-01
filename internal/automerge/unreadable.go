package automerge

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/temporal"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/reponame"
)

// ErrTypeUnreadable is the Temporal error type of a failure to read the PR,
// its repo or its checks from GitHub. Only this kind makes the workflow run
// ReportUnreadable: a failed Save, comment or merge call says nothing about
// the PR's diff and must never rewrite the verdict.
const ErrTypeUnreadable = "UnreadablePR"

// unreadable wraps a GitHub read failure as the typed, retryable error.
func unreadable(what string, err error) error {
	return temporal.NewApplicationErrorWithCause(what+": "+err.Error(), ErrTypeUnreadable, err)
}

// IsUnreadable reports whether err (as the workflow sees it, wrapped by the
// activity error) is a GitHub read failure.
func IsUnreadable(err error) bool {
	var app *temporal.ApplicationError
	return errors.As(err, &app) && app.Type() == ErrTypeUnreadable
}

// errTypeReportWaits is the Temporal error type of a report that has to wait: the
// record has no room for the head now, an earlier try of the same report holds it,
// or a merge of the pull request may be going on. The workflow reports again until the holds are too old.
const errTypeReportWaits = "ReportWaits"

func errReportWaits() error {
	return temporal.NewNonRetryableApplicationError("the report of the pull request has to wait", errTypeReportWaits, nil)
}

func reportWaits(err error) bool {
	var app *temporal.ApplicationError
	return errors.As(err, &app) && app.Type() == errTypeReportWaits
}

// ReportUnreadable is what the workflow runs when the PR could not be read
// after all the retries (GitHub kept failing on the PR or its file list). With
// the tier gates on it records the actual tier as unavailable and comments
// once, so the task does not sit silent: nothing was merged, and a person can
// see why. With the gates off it does nothing, as before.
func (a *Activity) ReportUnreadable(ctx context.Context, in Input, why string) error {
	err := a.report(ctx, in, why)
	uerr := a.untie(ctx, in) // also with the gates off: a look may have failed after the merge was recorded
	if err != nil {
		a.untieLater(ctx, in, uerr)
		return err
	}
	return uerr
}

func (a *Activity) report(ctx context.Context, in Input, why string) error {
	taskID, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil || in.TenantID == "" || in.PR <= 0 || !reponame.Valid(in.Repo) || !gitsha.Full(in.SHA) {
		return temporal.NewNonRetryableApplicationError("bad auto-merge input", "BadInput", err)
	}
	if a.Tiers == nil {
		return nil
	}
	in.Repo = strings.ToLower(in.Repo)
	ctx = systemCtx(ctx, in.TenantID)
	t, err := a.Tasks.Get(ctx, taskID)
	if err != nil {
		return fmt.Errorf("load task: %w", err)
	}
	on, err := a.Tiers.GatesOn(ctx, t)
	if err != nil || !on {
		return err
	}
	// GitHub first: a merge that it shows is in a record that is read after it.
	began := a.now()
	pr, prErr := a.readAgain(ctx, in, t)
	rec, err := a.record(ctx, t)
	if err != nil {
		return err
	}
	if prErr == nil { // it could be read now
		if rec, err = a.notMerged(ctx, in, t, rec, &pr, began); err != nil {
			return err
		}
	}
	in = atFinish(rec, in) // notMerged may have read the record again
	at, pr := a.placeOf(in, rec, pr, prErr)
	switch at {
	case reportNot:
		return nil
	case reportLater:
		if _, own := ours(rec, in); own && pr.Merged && pr.HeadSHA == in.SHA {
			if err = a.keepMerged(ctx, in, t, pr.MergeSHA); err != nil {
				return err
			}
		}
		return errReportWaits()
	case reportMerged:
		// Known from the record alone, it has no commit here, and the record keeps its own.
		passed, _ := ours(rec, in)
		res, ferr := a.finishMerged(ctx, in, t, pr.MergeSHA, passed)
		if ferr == nil && res.Action == ActionWait {
			return errReportWaits()
		}
		return ferr
	case reportNoAnswer:
		return a.sayNoAnswer(ctx, in, t, why)
	case reportIt:
	}
	rec, wait, err := a.tellLeft(ctx, in, t, rec, &Decision{})
	if err != nil {
		return err
	}
	if wait {
		return errReportWaits()
	}
	reason := truncate(why) + "; " + tasktier.UnavailableMark
	// Said before on this head: GitHub's words can differ each time, by a request id or a time.
	if e := rec.FindAutoMerge(in.Repo, in.PR, in.SHA); e != nil && strings.HasSuffix(e.Reason, tasktier.UnavailableMark) {
		reason = e.Reason
	}
	entry := model.AutoMerge{Repo: in.Repo, Number: in.PR, SHA: in.SHA, Outcome: model.AutoMergeNotMerged, Reason: reason, At: a.now()}
	_, err = a.sayWhen(ctx, t, &entry, func(rec *model.Delivery) error {
		// The record may be a newer one than above, on each try.
		if now, _ := a.placeOf(in, rec, pr, prErr); now != reportIt {
			wait = true
			return model.ErrOvertaken
		}
		refused := rec.Settle(&entry)
		wait = refused != nil && (errors.Is(refused, model.ErrToFinish) || !rec.SaysOther(&entry))
		return refused
	}, a.Tasks.Comment, func() (string, error) {
		if _, jerr := a.Tiers.JudgeMerge(ctx, t, tasktier.Diff{Unavailable: why}); jerr != nil {
			return "", fmt.Errorf("record unavailable tier: %w", jerr)
		}
		return fmt.Sprintf("PR #%d not merged: %s", in.PR, reason), nil
	})
	if err == nil && wait {
		return errReportWaits()
	}
	return err
}

// place is what the record and GitHub, read once more, say about a report.
type place int

const (
	reportIt       place = iota // the pull request is not merged, or cannot be read
	reportNot                   // the world moved on
	reportLater                 // a merge of the pull request may be going on
	reportMerged                // our merge of this head went through and is not finished: its answer was lost, or the comment failed
	reportNoAnswer              // a merge was sent, and neither its answer nor GitHub says how it ended
)

// placeOf: the report comes after the retries, so the world may have moved on. It
// is not needed when an entry of this PR says that it is merged, or when GitHub now
// shows it merged, closed, or at another head: the verdict then belongs to the newer
// event. A merge call, also one of an earlier head or below a verdict, delays the report only
// while it may be going on, so that the look that sent it can end it. After
// that GitHub says how the call ended: an open pull request was not merged.
func (a *Activity) placeOf(in Input, rec *model.Delivery, pr PRState, err error) (place, PRState) {
	merged, sent, live := a.mergesOf(in, rec)
	if merged && !noCommit(rec, in) {
		return reportNot, PRState{}
	}
	if merged {
		if err == nil && pr.Merged && pr.HeadSHA == in.SHA {
			return reportMerged, pr // finished, only its commit is missing
		}
		return reportNot, pr
	}
	_, own := ours(rec, in)
	known := rec.FindPR(in.Repo, in.PR)
	toFinish := rec.FindFinish(in.Repo, in.PR, in.SHA) != nil
	switch {
	case err == nil && pr.Merged && !live && pr.HeadSHA == in.SHA && own:
		return reportMerged, pr
	case toFinish && !live:
		return reportMerged, PRState{} // a look saw the merge, whatever GitHub shows now, but the task was not told
	case toFinish:
		return reportLater, pr
	case err == nil && !pr.Merged && (!pr.Open || pr.HeadSHA != in.SHA), err == nil && pr.Merged && !live:
		return reportNot, pr
	case live:
		return reportLater, pr
	case known != nil && known.State == model.PRMerged: // the event of the merge came, maybe after GitHub was read
		if known.HeadSHA == in.SHA && own {
			return reportMerged, PRState{} // recorded, but the task was not told
		}
		return reportNot, pr
	case err != nil && sent:
		return reportNoAnswer, pr
	case sent:
		return reportLater, pr // the call was going on when GitHub was read
	}
	return reportIt, pr
}

// mergesOf says what the record knows of merges of the PR, at any head: it is
// merged, a merge was sent, and one may be going on now.
func (a *Activity) mergesOf(in Input, rec *model.Delivery) (merged, sent, live bool) {
	for i := range rec.AutoMerges {
		if e := &rec.AutoMerges[i]; strings.EqualFold(e.Repo, in.Repo) && e.Number == in.PR {
			merged = merged || e.Outcome == model.AutoMergeMerged
			sent = sent || rec.Sent(e.Repo, e.Number, e.SHA) != nil
			live = live || e.MergeGoingOn(a.now())
		}
	}
	return merged, sent, live
}

func (a *Activity) readAgain(ctx context.Context, in Input, t *taskmodel.Task) (PRState, error) {
	repo, err := a.GitHub.Open(ctx, in.TenantID, t.ProjectID, in.Repo)
	if err != nil {
		return PRState{}, err
	}
	return repo.PullRequest(ctx, in.PR)
}

// sayNoAnswer tells the task, once for each head, that nobody knows whether the pull
// request is merged. It holds the pull request meanwhile, so nothing merges it or says
// that it is merged before the task was told. GitHub may have been slow to fail: a look that
// merges or merged it since then, or tells the task about it, makes the report start over.
// The call stays in the record: a later look finds by it that the merge was ours.
func (a *Activity) sayNoAnswer(ctx context.Context, in Input, t *taskmodel.Task, why string) error {
	by, held := bson.NewObjectID(), false // held: by the last run of the function
	_, _, err := delivery.Change(ctx, a.Records, recordOf(t), func(rec *model.Delivery) bool {
		held = rec.HoldUnanswered(in.Repo, in.PR, by, a.now()) == nil
		return held
	})
	if err != nil {
		return err
	}
	if !held {
		return errReportWaits()
	}
	defer a.letGo(context.WithoutCancel(ctx), t, in.PR, func(rec *model.Delivery) error { return rec.LeaveUnanswered(by) })
	if _, err = a.Tiers.JudgeMerge(ctx, t, tasktier.Diff{Unavailable: why}); err != nil {
		return fmt.Errorf("record unavailable tier: %w", err)
	}
	reason := truncate(why) + "; " + tasktier.UnavailableMark
	key := sayKey(&model.AutoMerge{Repo: in.Repo, Number: in.PR, SHA: in.SHA, Outcome: model.AutoMergeMerging})
	return a.comment(ctx, t, key, fmt.Sprintf("PR #%d: a merge was sent to GitHub and got no answer, and the PR cannot be read now. Look on GitHub whether it is merged. %s", in.PR, reason))
}
